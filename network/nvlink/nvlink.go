// SPDX-License-Identifier: Apache-2.0

// Package nvlink is an NVLink domain of a site, for a program that serves it inside, as NMX-C. It is the one network that brings
// gRPC.
package nvlink

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/nmxc"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/nmxc/gpuid"
)

// Config is what a domain needs to know beside the site.
type Config struct {
	Dir             string                                    // of the partitions, of one Network at a time
	Primary         string                                    // the primary switch, "" for the first that a GPU has a cable to
	Address         string                                    // of NMX-C, as UFM's
	BMC             func(enclosure string) (gpuid.BMC, error) // where the ids of an enclosure's GPUs are read, nil for no ids
	GPUPort         *regexp.Regexp                            // a GPU's ports, its number in the first group, nil for the default
	GPUProcessor    *regexp.Regexp                            // the Id of a GPU's Processor in Redfish, likewise
	MulticastGroups uint32                                    // that the partitions may be given in all, 0 for no limit
	Name, Version   string                                    // of the program, for Hello
	Certificates    []tls.Certificate                         // none for plain text
	Clients         *x509.CertPool                            // who signs the clients' certificates, nil for clients without
}

// Network is a network.Network, and what NVLink alone has. It owns the partitions and the domain's UUID.
type Network struct {
	*network.Network
	e *engine
}

type engine struct {
	site       network.Site
	partitions *partition.Domain
	server     *nmxc.Server
	ids        *gpuid.Reader
	address    string
	gate       *gate.Gate
	report     network.Report
}

// Open is a network that Start runs. It has Config.Dir for itself until Close.
func Open(ctx context.Context, site network.Site, c Config) (*Network, error) {
	for _, p := range []struct {
		name, otherwise string
		is              **regexp.Regexp
	}{{"GPUPort", DefaultGPUPort, &c.GPUPort}, {"GPUProcessor", DefaultGPUProcessor, &c.GPUProcessor}} {
		if *p.is == nil {
			*p.is = regexp.MustCompile(p.otherwise)
		}
		if (*p.is).NumSubexp() < 1 {
			return nil, fmt.Errorf("%s has no group, for the GPU's number: %s", p.name, *p.is)
		}
	}
	if c.BMC == nil {
		c.BMC = func(string) (gpuid.BMC, error) { return gpuid.BMC{}, gpuid.ErrNoBMC }
	}
	address, err := gate.Settle(ctx, c.Address, len(c.Certificates) == 0)
	if err != nil {
		return nil, err
	}
	state, _ := site.Source.State()
	if c.Primary == "" {
		if c.Primary = first(state.Links, c.GPUPort); c.Primary == "" {
			return nil, errors.New("no cable of the site ends at a GPU")
		}
	}
	if _, ok := state.Enclosures[c.Primary]; !ok {
		return nil, fmt.Errorf("no link of the site ends at the primary, %s", c.Primary)
	}
	partitions, err := partition.OpenDomain(filepath.Join(c.Dir, "partitions.json"), "nvlink/"+c.Primary, c.MulticastGroups)
	if err != nil {
		return nil, err
	}
	e := &engine{partitions: partitions, address: address}
	n, report := network.New(site, e, partitions)
	e.report, e.site = report, report.Site()
	e.ids = gpuid.New(c.BMC, c.GPUProcessor, e.site.Log)
	e.gate = gate.New(func(all []fabric.Fault) { e.report.Faults("nmxc", all) })
	e.server = &nmxc.Server{Fabric: e.site.Source, Primary: c.Primary, IDs: e.ids, Partitions: partitions, GPUPort: c.GPUPort,
		Name: c.Name, Version: c.Version, Certificates: c.Certificates, Clients: c.Clients}
	return &Network{n, e}, nil
}

// first is the first switch that a GPU has a cable to.
func first(links []fabric.Link, gpuPort *regexp.Regexp) string {
	for _, l := range links {
		if gpuPort.MatchString(l.A.Port) {
			return l.B.Enclosure
		} else if gpuPort.MatchString(l.B.Port) {
			return l.A.Enclosure
		}
	}
	return ""
}

// NMXC is the address of NMX-C.
func (n *Network) NMXC() string { return n.e.address }

func (e *engine) Run(ctx context.Context) error {
	group, ctx := held.New(ctx)
	defer group.Wait()
	defer group.End()
	group.Go(func() {
		gate.TellMoved(ctx, e.site.Source, e.site.Log, func(end fabric.End) bool {
			return e.server.GPUPort.MatchString(end.Port)
		})
	})
	group.Go(func() { e.ids.Follow(ctx, e.site.Source, e.server.GPUs) })
	err := e.gate.Serve(ctx, e.site.Source, e.server.Primary, e.address, e.report.Up, e.server.Serve)
	return cmp.Or(group.Err(), err)
}

func (e *engine) Fail(_ context.Context, f fabric.Fault) error { return e.set(f, true) }
func (e *engine) Mend(_ context.Context, f fabric.Fault) error { return e.set(f, false) }

func (e *engine) set(f fabric.Fault, on bool) error {
	if f.Kind != fabric.APIDown {
		return fabric.ErrKind
	}
	return e.gate.Set(on)
}
