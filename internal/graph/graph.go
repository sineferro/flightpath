// SPDX-License-Identifier: Apache-2.0

// Package graph answers questions in GraphQL about the networks of a site: what hangs on what, and how it is now. It holds no
// fact: each question takes the state of one moment, and walks the cables from either side.
package graph

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/api/gqlguard"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
)

// maxAnswer is the most bytes of an answer, by 16 for each field and those of its texts.
const maxAnswer = 8 << 20

// Design is what the files of the networks say, and no state has.
type Design struct {
	Switches []string          // the enclosures that are switches
	Ports    []fabric.End      // every port, those without a cable too
	Network  map[string]string // of each cable, by the name of its link
}

// Graph answers questions about one site. It is safe for concurrent use.
type Graph struct {
	state  func() fabricapi.State
	schema *gqlguard.Schema

	netOf    map[string]string
	switches map[string]bool
	ports    map[string][]string // by enclosure, sorted
}

// New is the graph of a site, whose state each question takes once. It panics where the schema and the types here do not fit.
func New(d Design, state func() fabricapi.State) *Graph {
	g := &Graph{state: state, schema: gqlguard.New(Schema, &root{}, maxAnswer), netOf: d.Network,
		switches: map[string]bool{}, ports: map[string][]string{}}
	for _, name := range d.Switches {
		g.switches[name] = true
	}
	for _, e := range d.Ports {
		g.ports[e.Enclosure] = append(g.ports[e.Enclosure], e.Enclosure+"/"+e.Port)
	}
	for _, all := range g.ports {
		slices.Sort(all)
	}
	return g
}

// Ask answers a question, all of it of one moment, and gives the number of the newest event then and the time. operation is the
// one to answer of several, "" for the only one. Its errors are those of gqlguard.
func (g *Graph) Ask(ctx context.Context, text, operation string,
	variables map[string]any) (data json.RawMessage, seq uint64, now time.Time, err error) {
	data, err = g.schema.Ask(ctx, func(b *gqlguard.Budget) any {
		q := g.question(b)
		seq, now = q.is.Seq, q.is.Now
		return q
	}, text, operation, variables)
	return data, seq, now, err
}

// question is one that is being answered.
type question struct {
	*Graph
	*gqlguard.Budget
	is fabricapi.State

	links       map[string]int // by name
	cabled      map[string]int // by port, the link whose cable is meant for it
	plugged     map[string]int // by port, the link whose plug is in it
	enclosures  []string       // sorted
	networkList []string       // sorted
}

func (g *Graph) question(b *gqlguard.Budget) *question {
	q := &question{Graph: g, Budget: b, is: g.state(), links: map[string]int{}, cabled: map[string]int{},
		plugged: map[string]int{}}
	for i, l := range q.is.Facts.Links {
		q.links[l.A], q.cabled[l.A], q.cabled[l.B] = i, i, i
		for _, port := range []string{l.A, at(l)} {
			// A pulled plug can be at a port where another is in, which is then the one of the port.
			if _, is := q.plugged[port]; !is || !q.is.Facts.Paths[l.A].Out {
				q.plugged[port] = i
			}
		}
	}
	q.enclosures = slices.Sorted(maps.Keys(q.is.Enclosures))
	q.networkList = slices.Sorted(maps.Keys(q.is.Networks))
	return q
}

// at is the port that the plug of the B end is in.
func at(l fabricapi.Link) string {
	if l.To != "" {
		return l.To
	}
	return l.B
}

func enclosureOf(port string) string {
	name, _, _ := strings.Cut(port, "/")
	return name
}

// linksAt is the links that have an end at an enclosure, in the order of the files.
func (q *question) linksAt(name string) (all []int) {
	for i, l := range q.is.Facts.Links {
		if enclosureOf(l.A) == name || enclosureOf(at(l)) == name {
			all = append(all, i)
		}
	}
	return all
}

// networksAt is those of the cables that an enclosure has.
func (q *question) networksAt(name string) []string {
	all := map[string]bool{}
	for _, port := range q.ports[name] {
		if i, is := q.cabled[port]; is {
			all[q.netOf[q.is.Facts.Links[i].A]] = true
		}
	}
	return slices.Sorted(maps.Keys(all))
}

// cutOff is an enclosure none of whose links is up.
func (q *question) cutOff(name string) bool {
	return !slices.ContainsFunc(q.linksAt(name), func(i int) bool { return q.is.Facts.Links[i].Up })
}
