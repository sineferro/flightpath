// SPDX-License-Identifier: Apache-2.0

package graph

import (
	"context"
	"maps"
	"slices"

	"github.com/sineferro/libhootl/api/gqlguard"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
)

// The types of the schema, each the question that came by it and what it is. Their methods are its fields.
type (
	root    struct{}
	network struct {
		q    *question
		name string
	}
	enclosure struct {
		q    *question
		name string
	}
	port struct {
		q    *question
		name string
	}
	link struct {
		q *question
		i int
	}
	cause struct {
		q  *question
		is fabricapi.Cause
	}
	fault struct {
		q       *question
		network string
		is      fabric.Fault
	}

	byName struct{ Name string }
	byUp   struct{ Up *bool }
)

func in(ctx context.Context) *question { return gqlguard.About[*question](ctx) }

func list[A, B any](q *question, all []A, as func(A) *B) []*B {
	if !q.Visit(len(all)) {
		return nil
	}
	are := make([]*B, len(all))
	for i, a := range all {
		are[i] = as(a)
	}
	return are
}

func one[T any](q *question, is bool, t T) *T {
	if !is || !q.Visit(1) {
		return nil
	}
	return &t
}

func (q *question) text(s string) *string {
	if s == "" {
		return nil
	}
	s = q.Text(s)
	return &s
}

func (q *question) network(name string) *network     { return &network{q, name} }
func (q *question) enclosure(name string) *enclosure { return &enclosure{q, name} }
func (q *question) port(name string) *port           { return &port{q, name} }
func (q *question) link(i int) *link                 { return &link{q, i} }

func (q *question) allEnclosures(are func(string) bool) []*enclosure {
	return list(q, slices.DeleteFunc(slices.Clone(q.enclosures), func(name string) bool { return !are(name) }), q.enclosure)
}

func (q *question) someLinks(all []int, up *bool) []*link {
	if up != nil {
		all = slices.DeleteFunc(all, func(i int) bool { return q.is.Facts.Links[i].Up != *up })
	}
	return list(q, all, q.link)
}

func (q *question) faultsOf(networks []string, are func(fabric.Fault) bool) []*fault {
	var all []fault
	for _, name := range networks {
		for _, f := range q.is.Networks[name].Faults {
			if are(f) {
				all = append(all, fault{q, name, f})
			}
		}
	}
	return list(q, all, func(f fault) *fault { return &f })
}

func (*root) Networks(ctx context.Context) []*network {
	q := in(ctx)
	return list(q, q.networkList, q.network)
}

func (*root) Network(ctx context.Context, a byName) *network {
	q := in(ctx)
	_, is := q.is.Networks[a.Name]
	return one(q, is, network{q, a.Name})
}

func (*root) Enclosures(ctx context.Context) []*enclosure {
	return in(ctx).allEnclosures(func(string) bool { return true })
}

func (*root) Enclosure(ctx context.Context, a byName) *enclosure {
	q := in(ctx)
	_, is := q.is.Enclosures[a.Name]
	return one(q, is, enclosure{q, a.Name})
}

func (*root) Switches(ctx context.Context) []*enclosure {
	q := in(ctx)
	return q.allEnclosures(func(name string) bool { return q.switches[name] })
}

func (*root) Hosts(ctx context.Context, a struct{ CutOff *bool }) []*enclosure {
	q := in(ctx)
	return q.allEnclosures(func(name string) bool {
		return !q.switches[name] && (a.CutOff == nil || q.Visit(1) && q.cutOff(name) == *a.CutOff)
	})
}

func (*root) Links(ctx context.Context, a byUp) []*link {
	q := in(ctx)
	return q.someLinks(slices.Sorted(maps.Values(q.links)), a.Up)
}

func (*root) Link(ctx context.Context, a struct{ A string }) *link {
	q := in(ctx)
	i, is := q.links[a.A]
	return one(q, is, link{q, i})
}

func (*root) Port(ctx context.Context, a byName) *port {
	q := in(ctx)
	return one(q, slices.Contains(q.ports[enclosureOf(a.Name)], a.Name), port{q, a.Name})
}

func (*root) Faults(ctx context.Context) []*fault {
	q := in(ctx)
	return q.faultsOf(q.networkList, func(fabric.Fault) bool { return true })
}

func (n *network) is() fabricapi.Network { return n.q.is.Networks[n.name] }
func (n *network) Name() string          { return n.q.Text(n.name) }
func (n *network) Kind() string          { return n.q.Text(n.is().Kind) }
func (n *network) Phase() string         { return n.q.Text(string(n.is().Phase)) }
func (n *network) Reason() *string       { return n.q.text(string(n.is().Reason)) }
func (n *network) Failures() int32       { return int32(n.is().Failures) } //nolint:gosec // it counts failures of one run
func (n *network) Trouble() *string      { return n.q.text(n.is().Trouble) }

func (n *network) Nmxc() *string {
	if at := n.is().NVLink; at != nil {
		return n.q.text(at.NMXC)
	}
	return nil
}

func (n *network) Ufm() *string {
	if at := n.is().InfiniBand; at != nil {
		return n.q.text(at.UFM)
	}
	return nil
}

func (n *network) Links(a byUp) []*link {
	var all []int
	for i, l := range n.q.is.Facts.Links {
		if n.q.netOf[l.A] == n.name {
			all = append(all, i)
		}
	}
	return n.q.someLinks(all, a.Up)
}

func (n *network) Enclosures() []*enclosure {
	return n.q.allEnclosures(func(name string) bool { return n.q.Visit(1) && slices.Contains(n.q.networksAt(name), n.name) })
}

func (n *network) Faults() []*fault {
	return n.q.faultsOf([]string{n.name}, func(fabric.Fault) bool { return true })
}

func (e *enclosure) Name() string  { return e.q.Text(e.name) }
func (e *enclosure) Switch() bool  { return e.q.switches[e.name] }
func (e *enclosure) Powered() bool { return e.q.is.Enclosures[e.name].Powered }
func (e *enclosure) Life() int32   { return int32(e.q.is.Enclosures[e.name].Life) } //nolint:gosec // it counts restores
func (e *enclosure) Device() *device {
	d := e.q.is.Enclosures[e.name].Device
	if d == nil {
		return nil
	}
	return &device{e.q, d}
}

type device struct {
	q  *question
	is *fabricapi.Device
}

func (d *device) State() string        { return d.q.Text(d.is.State) }
func (d *device) Accelerator() *string { return d.optional(d.is.Accelerator) }
func (d *device) Console() *string     { return d.optional(d.is.Console) }

func (d *device) optional(text string) *string {
	if text == "" {
		return nil
	}
	text = d.q.Text(text)
	return &text
}

func (d *device) Management() []*forward {
	return list(d.q, slices.Sorted(maps.Keys(d.is.Management)), func(name string) *forward {
		return &forward{d.q, name, d.is.Management[name]}
	})
}

type forward struct {
	q    *question
	name string
	is   fabric.Forward
}

func (f *forward) Name() string     { return f.q.Text(f.name) }
func (f *forward) Address() string  { return f.q.Text(f.is.Address) }
func (f *forward) Protocol() string { return f.q.Text(f.is.Protocol) }

func (e *enclosure) CutOff() bool { return e.q.Visit(1) && e.q.cutOff(e.name) }
func (e *enclosure) Ports() []*port {
	return list(e.q, e.q.ports[e.name], e.q.port)
}
func (e *enclosure) Links() []*link { return e.q.someLinks(e.q.linksAt(e.name), nil) }
func (e *enclosure) Networks() []*network {
	return list(e.q, e.q.networksAt(e.name), e.q.network)
}
func (e *enclosure) Faults() []*fault {
	return e.q.faultsOf(e.q.networkList, func(f fabric.Fault) bool { return f.Of == e.name })
}

func (p *port) Name() string          { return p.q.Text(p.name) }
func (p *port) Enclosure() *enclosure { return p.q.enclosure(enclosureOf(p.name)) }
func (p *port) Cable() *link          { i, is := p.q.cabled[p.name]; return one(p.q, is, link{p.q, i}) }
func (p *port) Plugged() *link        { i, is := p.q.plugged[p.name]; return one(p.q, is, link{p.q, i}) }

func (p *port) Peer() *port {
	i, is := p.q.plugged[p.name]
	if !is {
		return nil
	}
	l := p.q.is.Facts.Links[i]
	other := l.A
	if p.name == l.A {
		other = at(l)
	}
	return one(p.q, true, port{p.q, other})
}

func (p *port) Guid() *string {
	for _, n := range p.q.is.Networks {
		if n.InfiniBand != nil && n.InfiniBand.GUIDs[p.name] != "" {
			return p.q.text(n.InfiniBand.GUIDs[p.name])
		}
	}
	return nil
}

func (p *port) Network() *network {
	i, is := p.q.cabled[p.name]
	if !is {
		return nil
	}
	name := p.q.netOf[p.q.is.Facts.Links[i].A]
	return one(p.q, true, network{p.q, name})
}

func (l *link) is() fabricapi.Link { return l.q.is.Facts.Links[l.i] }
func (l *link) A() *port           { return l.q.port(l.is().A) }
func (l *link) B() *port           { return l.q.port(l.is().B) }
func (l *link) At() *port          { return l.q.port(at(l.is())) }
func (l *link) Up() bool           { return l.is().Up }
func (l *link) Out() bool          { return l.q.is.Facts.Paths[l.is().A].Out }
func (l *link) Loss() float64      { return l.is().Loss }
func (l *link) Delay() string      { return l.q.Text(l.is().Delay.String()) }
func (l *link) Network() *network  { return l.q.network(l.q.netOf[l.is().A]) }
func (l *link) Why() []*cause {
	return list(l.q, l.is().Why, func(c fabricapi.Cause) *cause { return &cause{l.q, c} })
}

func (c *cause) Cause() string  { return c.q.Text(c.is.Cause) }
func (c *cause) Value() *string { return c.q.text(c.is.Value) }
func (c *cause) Enclosure() *enclosure {
	return one(c.q, c.is.Enclosure != "", enclosure{c.q, c.is.Enclosure})
}

func (f *fault) Kind() string      { return f.q.Text(string(f.is.Kind)) }
func (f *fault) Of() *string       { return f.q.text(f.is.Of) }
func (f *fault) Network() *network { return f.q.network(f.network) }
func (f *fault) Enclosure() *enclosure {
	_, is := f.q.is.Enclosures[f.is.Of]
	return one(f.q, is, enclosure{f.q, f.is.Of})
}
