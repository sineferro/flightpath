// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
)

// room is a dragonfly with empty ports at each switch.
type room struct {
	Told
	used  int
	moved map[string]bool // the ports that a plug was put in
}

func roomy(t *testing.T, d dragonfly.Design) *room {
	t.Helper()
	n, err := cabling.Dragonfly(d, 40)
	if err != nil {
		t.Fatal(err)
	}
	told := Cabled("net", &cabling.Design{Network: n, Technology: "NDR", Lanes: 4, Shape: cabling.Classic})
	return &room{Told: told, moved: map[string]bool{}}
}

// switchOf is that of a port.
func switchOf(port string) string {
	name, _, _ := strings.Cut(port, "/")
	return name
}

func groupOf(port string) string { return port[:min(len(port), len("group-1"))] }

// ends is a cable between two groups that is as it was made, by its end in each.
func (r *room) ends(t *testing.T, from, to string) (here, there *string) {
	t.Helper()
	for i := range r.Cables {
		c := &r.Cables[i].Cable
		for _, e := range [][2]*string{{&c.A, &c.B}, {&c.B, &c.A}} {
			if groupOf(*e[0]) == from && groupOf(*e[1]) == to && !r.moved[c.A] && !r.moved[c.B] {
				return e[0], e[1]
			}
		}
	}
	t.Fatal("no cable from", from, "to", to)
	return nil, nil
}

// plug has an end be at an empty port of a switch.
func (r *room) plug(end *string, at string) {
	*end = fmt.Sprintf("%s/%d", at, 40-r.used)
	r.moved[*end] = true
	r.used++
}

// aside plugs an end at the next of so many routers of its group.
func (r *room) aside(end *string, routers int) {
	name := switchOf(*end)
	n := int(name[len(name)-1]-'0')%routers + 1
	r.plug(end, fmt.Sprint(name[:len(name)-1], n))
}

// A cable that is at a wrong router, or in a wrong group, or missing, counts once, whatever others are.
func TestWideCablesCountOnce(t *testing.T) {
	t.Parallel()
	within := func(t *testing.T, r *room, from, to string) {
		here, _ := r.ends(t, from, to)
		r.aside(here, 4)
	}
	bothEnds := func(t *testing.T, r *room, from, to string) {
		here, there := r.ends(t, from, to)
		r.aside(here, 4)
		r.aside(there, 4)
	}
	missing := func(t *testing.T, r *room, from, to string) {
		here, _ := r.ends(t, from, to)
		r.Cables = slices.DeleteFunc(r.Cables, func(c Link) bool { return c.A == *here || c.B == *here })
	}
	elsewhere := func(t *testing.T, r *room, from, to string) {
		_, there := r.ends(t, from, to)
		r.plug(there, "group-9-router-2")
	}
	for name, c := range map[string]struct {
		off int
		do  func(t *testing.T, r *room)
	}{
		"within a group": {1, func(t *testing.T, r *room) { within(t, r, "group-1", "group-2") }},
		"two of one group": {2, func(t *testing.T, r *room) {
			within(t, r, "group-1", "group-2")
			within(t, r, "group-1", "group-8")
		}},
		"two of two groups": {2, func(t *testing.T, r *room) {
			within(t, r, "group-1", "group-2")
			within(t, r, "group-3", "group-7")
		}},
		"both ends of one": {1, func(t *testing.T, r *room) { bothEnds(t, r, "group-1", "group-2") }},
		"in a wrong group": {1, func(t *testing.T, r *room) { elsewhere(t, r, "group-1", "group-2") }},
		"missing":          {1, func(t *testing.T, r *room) { missing(t, r, "group-1", "group-2") }},
		"within, and missing": {2, func(t *testing.T, r *room) {
			within(t, r, "group-1", "group-2")
			missing(t, r, "group-1", "group-8")
		}},
		"within, and missing elsewhere": {2, func(t *testing.T, r *room) {
			within(t, r, "group-1", "group-2")
			missing(t, r, "group-3", "group-7")
		}},
		"within, and in a wrong group": {2, func(t *testing.T, r *room) {
			within(t, r, "group-1", "group-8")
			elsewhere(t, r, "group-1", "group-2")
		}},
		"all of these": {4, func(t *testing.T, r *room) {
			within(t, r, "group-1", "group-8")
			elsewhere(t, r, "group-1", "group-2")
			missing(t, r, "group-3", "group-7")
			bothEnds(t, r, "group-4", "group-5")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := roomy(t, dragonfly.Design{Groups: 9, Routers: 4, Terminals: 2, Trunk: 1, Global: 2})
			(&faulty{Told: r.Told}).untold() // or a cable at an empty port may stay
			c.do(t, r)
			for _, tolerated := range []int{c.off - 1, c.off} {
				r.Want.Tolerance.Cables = tolerated
				i := reported(t, r.Told).Networks[0].Intended[0]
				if i.Off != fmt.Sprint(c.off) || i.Passes != (tolerated == c.off) {
					t.Errorf("off by %q, want %d; with a tolerance of %d it passes: %v", i.Off, c.off, tolerated, i.Passes)
				}
			}
		})
	}
}

// With spines a cable to another group that is at a leaf is one too, and a spine without any is what no number says.
func TestWideCablesOfSpines(t *testing.T) {
	design := dragonfly.Design{Groups: 5, Routers: 2, Spines: 2, Terminals: 2, Trunk: 1, Global: 2}
	r := roomy(t, design)
	here, _ := r.ends(t, "group-1", "group-2")
	r.plug(here, "group-1-leaf-1")
	if off := reported(t, r.Told).Networks[0].Intended[0].Off; off != "1" {
		t.Errorf("a cable at a leaf: off by %q", off)
	}
	r = roomy(t, design)
	r.Cables = append(r.Cables, Link{Cable: Cable{"group-1-leaf-1/p40", "group-2-spine-1/p40"}})
	if off := reported(t, r.Told).Networks[0].Intended[0].Off; off != "1" {
		t.Errorf("a cable too many at a leaf: off by %q", off)
	}
	r = roomy(t, design)
	spine := slices.IndexFunc(r.Switches, func(s Switch) bool { return s.Name == "group-1-spine-1" })
	more := r.Switches[spine].as("group-1-spine-3")
	r.Switches = append(r.Switches, more)
	for i := range 2 {
		c := Cable{fmt.Sprintf("group-1-leaf-%d/p40", i+1), more.Ports[i].Name}
		r.Cables = append(r.Cables, Link{Cable: c})
	}
	if i := reported(t, r.Told).Networks[0].Intended[0]; i.Is != rails.No || i.Off != "" {
		t.Errorf("a spine without cables to other groups: %+v", i)
	}
}

// as is a switch like this one with another name.
func (s Switch) as(name string) Switch {
	s.Ports = slices.Clone(s.Ports)
	for i := range s.Ports {
		s.Ports[i].Name = strings.Replace(s.Ports[i].Name, s.Name, name, 1)
	}
	s.Name = name
	return s
}
