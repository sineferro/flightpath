// SPDX-License-Identifier: Apache-2.0

// Package ether is the Ethernet of a site, for a program that runs it inside.
package ether

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/device"
	"github.com/sineferro/flightpath/internal/ethernet"
	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/network"
)

// Network is a network.Network, and what Ethernet alone has. It owns nothing that a snapshot needs.
type Network struct {
	*network.Network
	e *engine
}

type engine struct {
	site   network.Site
	config ethernet.Config
	now    atomic.Pointer[ethernet.Fabric] // of the last run
	listen atomic.Pointer[string]
	report network.Report

	plan    Plan
	devices device.Config
	running atomic.Pointer[running] // the devices of the last run, nil for none
}

// New is a network that Start runs. Where the configuration names no host's port, each has a pair of sockets,
// sockets/HOST-PORT.sw and .vm in Dir.
func New(site network.Site, c Config) (*Network, error) {
	// Before the sockets are given to the hosts' ports, as a device's are not among them.
	state, _ := site.Source.State()
	plan, devices, err := c.devices(state, cmp.Or(site.Log, slog.New(slog.DiscardHandler)))
	if err != nil {
		return nil, &network.SettingError{Setting: "devices", Err: err}
	}
	if _, real := site.Clock.(fabric.Real); len(c.Devices) > 0 && site.Clock != nil && !real {
		if _, answers := site.Clock.(gate.Scaled); !answers {
			return nil, errors.New("a network with devices goes by the real time: give its site no clock of its own")
		}
	}
	if len(c.Taps)+len(c.Sockets)+len(c.UDP)+len(c.Remote) == 0 {
		dir := filepath.Join(c.Dir, "sockets")
		if strings.Contains(dir, "%") {
			return nil, errPercent
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		each, err := ParsePattern("%h/%p=" + dir + "/%h-%p")
		if err != nil {
			return nil, err
		}
		c.Sockets = []Pattern{each}
	}
	e := &engine{plan: plan, devices: devices}
	n, report := network.New(site, e, nil)
	e.report, e.site = report, report.Site()
	if e.config, err = c.engine(e.site.Clock); err != nil {
		return nil, err
	}
	e.now.Store(ethernet.New(e.config, e.site.Log))
	e.listen.Store(new(string))
	return &Network{n, e}, nil
}

var errPercent = errors.New("the network's directory has a % in it: say where the hosts' sockets are, or give another directory")

// Neighbours is the file of what each switch hears by LLDP, by the switch's port as leaf-1/swp1. Of a network that is down it is
// what was last heard.
func (n *Network) Neighbours() string { return n.e.now.Load().Neighbours() }

// Listen is the address for hosts' ports on other computers, "" for none. It is there once the network is up.
func (n *Network) Listen() string { return *n.e.listen.Load() }

// Settle waits until the frames go over the cables as the source has them at the call, or later. A network that is down gives
// network.ErrDown. Of a device it waits until its QEMU has its power and its links, and not until it has booted.
func (n *Network) Settle(ctx context.Context) error {
	return n.e.report.Do(ctx, func(ctx context.Context) error {
		r := n.e.running.Load()
		if r != nil {
			r.look()
		}
		if err := n.e.now.Load().Settle(ctx); err != nil || r == nil {
			return err
		}
		_ = r.set.Settle(ctx) // one that failed says so by itself, and not by who asked
		r.look()
		return ctx.Err()
	})
}

func (e *engine) Run(ctx context.Context) (err error) {
	c := e.config
	var mu sync.Mutex
	var ofFrames, late error
	tell := func(change func()) {
		mu.Lock()
		defer mu.Unlock()
		change()
		e.report.Trouble(errors.Join(ofFrames, late))
	}
	c.Trouble = func(err error) { tell(func() { ofFrames = err }) }
	c.Faulty = func(all []fabric.Fault) { e.report.Faults("switches", all) }
	c.Cut = e.report.Cut
	var devices *running
	if len(e.devices.Machines) > 0 {
		if devices, err = e.start(ctx); err != nil {
			return err
		}
		e.running.Store(devices)
		// After all that uses them has ended.
		defer func() { err = errors.Join(err, devices.set.Close()) }()
		c.Devices = devices.set
	}
	f := ethernet.New(c, e.site.Log)
	e.now.Store(f)
	group, ctx := held.New(ctx)
	defer group.Wait()
	defer group.End()
	serve, end := context.WithCancelCause(ctx)
	defer end(nil)
	up := e.report.Up
	if devices != nil {
		devices.look() // so that the first look at the cables has them
		group.Go(func() {
			if err := devices.follow(serve, func(err error) { tell(func() { late = err }) }); err != nil {
				end(err)
			}
		})
		up = func() {
			group.Go(func() {
				// Up with each QEMU running its guest, and not with that booted.
				if err := devices.set.Settle(serve); err != nil {
					end(err)
					return
				}
				devices.look() // what it says once up has where each is reached
				e.report.Up()
			})
		}
	}
	// The switches follow a plug that is moved, so only a cable of another network is to be told of.
	group.Go(func() { gate.TellMoved(serve, e.site.Source, e.site.Log, func(fabric.End) bool { return false }) })
	err = f.Serve(serve, e.site.Source, func(listen string) {
		e.listen.Store(&listen)
		up()
	})
	if serve.Err() != nil && ctx.Err() == nil {
		err = context.Cause(serve)
	}
	return cmp.Or(group.Err(), err)
}

func (e *engine) Fail(ctx context.Context, f fabric.Fault) error { return e.now.Load().Fail(ctx, f) }
func (e *engine) Mend(ctx context.Context, f fabric.Fault) error { return e.now.Load().Mend(ctx, f) }
