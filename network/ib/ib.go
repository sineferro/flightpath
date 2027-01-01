// SPDX-License-Identifier: Apache-2.0

// Package ib is an InfiniBand fabric of a site, for a program that runs it inside: ibsim, OpenSM, the partitions and UFM's API.
package ib

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"

	"github.com/sineferro/libhootl/net/tlsfiles"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/ufm"
	"github.com/sineferro/flightpath/network"
)

// Config is what a fabric needs to know beside the site.
type Config struct {
	Ibsim, Umad2sim, OpenSM string     // programs, by path or as names of PATH, and the path of ibsim's library for others
	Dir                     string     // of one Network at a time
	Speed                   string     // one that CheckTechnology takes
	Manager                 fabric.End // the zero for the first adapter's port that has a cable
	// Adapter says whether a port is an adapter's, and SwitchPort whether it is a switch's, with its number. Without either they
	// go by the names of package cabling.
	Adapter       func(fabric.End) bool
	SwitchPort    func(fabric.End) (number int, is bool)
	Data          Data
	RoutingEngine string // OpenSM's option routing_engine, "" for minhop
	QoS           bool   // OpenSM's option qos
	Routes        bool   // whether to write what tells of the routes, into the directory routes in Dir
	SAQuery       string // the program saquery, by which Routes has the service levels. "" for none
	UFM           *UFM   // nil for no API
}

// Data is for the cards of guests, which send data: the address that they send it to, and their ports. The zero is for none.
type Data struct {
	Listen string // host:port, UDP over IPv4
	Ports  []DataPort
	Limits Limits
}

// Limits is how much of the cards' data each cable carries at most, in bytes a second and in each direction. The zero is for no
// limit. With one Network.Period tells what the cables did.
type Limits struct {
	Each int64
	Of   map[fabric.End]int64 // those of other cables, by either end
}

// DataPort is an adapter's port that a card is at.
type DataPort struct {
	At   fabric.End
	GUID string // the port's, as Network.GUIDs gives it, "" for the one that is made of its name
}

// UFM is the API by which others manage the partitions.
type UFM struct {
	Address string // host:port, of loopback where there is no certificate. The port 0 is settled once
	Token   string // that a client gives
	Version string // of UFM, to be told
	// Certificate names the files of the API's certificate, none for plain text. They are read again as they are renewed.
	Certificate tlsfiles.Files
}

// Network is a network.Network, and what InfiniBand alone has. It owns the partitions.
type Network struct {
	*network.Network
	e *engine
}

type engine struct {
	site       network.Site
	fabric     *infiniband.Fabric
	partitions *partition.Subnet
	api        *ufm.Server // nil for none
	address    string
	gate       *gate.Gate
	report     network.Report
}

func (c Config) engine(e *engine) infiniband.Config {
	return infiniband.Config{Ibsim: c.Ibsim, Umad2sim: c.Umad2sim, OpenSM: c.OpenSM, Dir: c.Dir, Speed: c.Speed,
		Manager: c.Manager, Adapter: c.Adapter, SwitchPort: c.SwitchPort, Data: c.Data.engine(), RoutingEngine: c.RoutingEngine,
		QoS: c.QoS, Limits: infiniband.Limits(c.Data.Limits), Routes: c.Routes, SAQuery: c.SAQuery,
		Trouble: func(err error) { e.report.Trouble(err) },
		Faulty:  func(all []fabric.Fault) { e.report.Faults("opensm", all) }}
}

func (d Data) engine() infiniband.Data {
	of := infiniband.Data{Listen: d.Listen}
	for _, p := range d.Ports {
		of.Ports = append(of.Ports, infiniband.DataPort(p))
	}
	return of
}

var errToken = errors.New("ib: UFM's API needs a token")

// Open is a network that Start runs. It has Config.Dir for itself until Close. The set of the site's cables is that of now, for
// as long as the network is there. Linux only.
func Open(ctx context.Context, site network.Site, c Config) (*Network, error) {
	if err := infiniband.Supported(); err != nil {
		return nil, err
	}
	e := &engine{}
	e.gate = gate.New(func(all []fabric.Fault) { e.report.Faults("ufm", all) })
	var err error
	var secured *tls.Config
	if u := c.UFM; u != nil {
		if u.Token == "" {
			return nil, errToken
		}
		if secured, err = gate.TLS(u.Certificate, site.Log); err != nil {
			return nil, err
		}
		if e.address, err = gate.Settle(u.Address, secured == nil); err != nil {
			return nil, err
		}
	}
	state, _ := site.Source.State()
	if e.fabric, err = infiniband.New(c.engine(e), state.Links); err != nil {
		return nil, err
	}
	if e.partitions, err = e.fabric.Partitions(); err != nil {
		return nil, err
	}
	n, report := network.New(site, e, e.partitions)
	e.report, e.site = report, report.Site()
	if u := c.UFM; u != nil {
		e.api = &ufm.Server{Site: e.site.Source, Manager: e.fabric.Manager.Enclosure, Fabric: e.fabric, Partitions: e.partitions,
			Token: u.Token, TLS: secured, Version: u.Version, Log: e.site.Log}
	}
	return &Network{n, e}, nil
}

// Environment is what a diagnostic program needs to see the fabric from the manager's port, while the network is up.
func (n *Network) Environment() map[string]string { return n.e.fabric.Environment() }

// GUIDs is the GUID of each port that is for a card, by enclosure/port, as 02:00:00:00:00:00:00:01. It is nil without
// cards.
func (n *Network) GUIDs() (all map[string]string) {
	for port, guid := range n.e.fabric.GUIDs() {
		if all == nil {
			all = map[string]string{}
		}
		text, _ := guid.MarshalText() //nolint:errcheck // it has none
		all[port] = string(text)
	}
	return all
}

// UFM is the address of the API, "" for none.
func (n *Network) UFM() string { return n.e.address }

// Settle waits until ibsim's links are as the source has them at the call, or later, and OpenSM runs where its enclosure has
// power. The routes follow in OpenSM's own time, and nothing here says when. A network that is down gives network.ErrDown.
func (n *Network) Settle(ctx context.Context) error { return n.e.report.Do(ctx, n.e.fabric.Settle) }

// Period ends the period since the last call, or since the network is up, and begins the next. It gives fabric.ErrNoLimit where
// cables have none, and network.ErrDown for a network that is down.
func (n *Network) Period(ctx context.Context) (p fabric.Period, err error) {
	if n.e.fabric.Limits.Each == 0 {
		return p, fabric.ErrNoLimit
	}
	err = n.e.report.Do(ctx, func(ctx context.Context) (err error) { p, err = n.e.fabric.Period(ctx); return err })
	return p, err
}

func (e *engine) Run(ctx context.Context) error {
	group, ctx := held.New(ctx)
	defer group.Wait()
	defer group.End()
	group.Go(func() {
		gate.TellMoved(ctx, e.site.Source, e.site.Log, func(end fabric.End) bool {
			_, is := e.fabric.SwitchPort(end)
			return is || e.fabric.Adapter(end)
		})
	})
	var served error
	err := e.fabric.Serve(ctx, e.site.Source, e.partitions, e.site.Log, func() {
		if e.api == nil {
			e.report.Up()
			return
		}
		group.Go(func() {
			defer group.End()
			served = e.gate.Serve(ctx, e.site.Source, e.api.Manager, e.address, e.report.Up, e.api.Serve)
		})
	})
	group.End()
	group.Wait()
	return cmp.Or(group.Err(), err, served)
}

func (e *engine) Fail(ctx context.Context, f fabric.Fault) error {
	return e.set(ctx, f, true, e.fabric.Fail)
}
func (e *engine) Mend(ctx context.Context, f fabric.Fault) error {
	return e.set(ctx, f, false, e.fabric.Mend)
}

func (e *engine) set(ctx context.Context, f fabric.Fault, on bool, do func(context.Context, fabric.Fault) error) error {
	switch {
	case f.Kind != fabric.APIDown:
		return do(ctx, f)
	case e.api == nil:
		return fabric.ErrNoAPI
	}
	return e.gate.Set(on)
}
