// SPDX-License-Identifier: Apache-2.0

// Package ether is the Ethernet of a site, for a program that runs it inside.
package ether

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/sineferro/flightpath/fabric"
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
}

// New is a network that Start runs. Where the configuration names no host's port, each has a pair of sockets,
// sockets/HOST-PORT.sw and .vm in Dir.
func New(site network.Site, c Config) (*Network, error) {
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
	e := &engine{}
	n, report := network.New(site, e, nil)
	e.report, e.site = report, report.Site()
	var err error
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
// network.ErrDown.
func (n *Network) Settle(ctx context.Context) error {
	return n.e.report.Do(ctx, func(ctx context.Context) error { return n.e.now.Load().Settle(ctx) })
}

func (e *engine) Run(ctx context.Context) error {
	c := e.config
	c.Trouble, c.Faulty = e.report.Trouble, func(all []fabric.Fault) { e.report.Faults("switches", all) }
	c.Cut = e.report.Cut
	f := ethernet.New(c, e.site.Log)
	e.now.Store(f)
	group, ctx := held.New(ctx)
	defer group.Wait()
	defer group.End()
	// The switches follow a plug that is moved, so only a cable of another network is to be told of.
	group.Go(func() { gate.TellMoved(ctx, e.site.Source, e.site.Log, func(fabric.End) bool { return false }) })
	err := f.Serve(ctx, e.site.Source, func(listen string) {
		e.listen.Store(&listen)
		e.report.Up()
	})
	return cmp.Or(group.Err(), err)
}

func (e *engine) Fail(ctx context.Context, f fabric.Fault) error { return e.now.Load().Fail(ctx, f) }
func (e *engine) Mend(ctx context.Context, f fabric.Fault) error { return e.now.Load().Mend(ctx, f) }
