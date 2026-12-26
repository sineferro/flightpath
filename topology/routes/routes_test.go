// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"errors"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestWay(t *testing.T) {
	n := network(t, fatTree(2, 2, 2).Parts)
	got, err := n.Way(Flow{From: 0, To: 3})
	want := []Channel{{End{"t0", 1}, End{"l0", 1}}, {End{"l0", 4}, End{"s1", 1}},
		{End{"s1", 2}, End{"l1", 4}}, {End{"l1", 2}, End{"t3", 1}}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("over a spine: %v, %v", got, err)
	}
	if got, err := n.Way(Flow{From: 2, To: 3}); err != nil || len(got) != 2 {
		t.Errorf("within a leaf: %v, %v", got, err)
	}
	for _, f := range []Flow{{From: 1, To: 1}, {From: 4}, {From: 1, To: 4}, {From: -1}, {To: 1, Path: 1}, {To: 1, Path: -1}} {
		if _, err := n.Way(f); !errors.Is(err, ErrInput) {
			t.Errorf("%v: %v", f, err)
		}
	}
}

// Each LID of a receiver has a way of its own.
func TestPaths(t *testing.T) {
	b := fatTree(2, 1, 2)
	b.Terminals[1].LID, b.Terminals[1].LMC = 4, 1
	for _, e := range []struct{ s, lid, port int }{{0, 4, 2}, {0, 5, 3}, {1, 4, 1}, {1, 5, 1},
		{2, 4, 2}, {2, 5, 2}, {3, 4, 2}, {3, 5, 2}} {
		b.route(b.Switches[e.s].Name, e.lid-1, e.port)
	}
	n := network(t, b.Parts)
	for path, spine := range []string{"s0", "s1"} {
		if way, err := n.Way(Flow{0, 1, path}); err != nil || way[1].To.Node != spine {
			t.Errorf("path %d: %v, %v", path, way, err)
		}
	}
	if len(slices.Collect(n.Faults())) != 0 {
		t.Error("a fault in whole tables")
	}
}

func TestFaults(t *testing.T) {
	type entry struct {
		at    string
		t, to int
	}
	least := Fault{From: "l0", Terminals: 2, To: "t2", LID: 3, Least: 3}
	for _, c := range []struct {
		name    string
		entries []entry
		why     Why
		at      End
		length  int
	}{
		{"no entry", []entry{{"l0", 2, NoPort}}, Unreachable, End{"l0", NoPort}, 0},
		{"no cable", []entry{{"l0", 2, 9}}, DeadEnd, End{"l0", 9}, 0},
		{"to another", []entry{{"l0", 2, 1}}, Astray, End{"l0", 1}, 0},
		{"to itself", []entry{{"s0", 2, 0}}, Astray, End{"s0", 0}, 0},
		{"a loop", []entry{{"s0", 2, 1}}, Loop, End{"l0", 3}, 0},
		{"a way round", []entry{{"s0", 2, 3}, {"l2", 2, 4}}, Detour, End{"s0", 3}, 5},
	} {
		b := fatTree(3, 2, 2)
		for _, e := range c.entries {
			b.route(e.at, e.t, e.to)
		}
		// Only l0 goes there by s0.
		b.route("l0", 2, 3)
		b.route("l2", 2, 4)
		for _, e := range c.entries {
			if e.at == "l0" {
				b.route(e.at, e.t, e.to)
			}
		}
		want := least
		want.Why, want.At, want.Switches = c.why, c.at, c.length
		n := network(t, b.Parts)
		if got := slices.Collect(n.Faults()); !slices.Equal(got, []Fault{want}) {
			t.Errorf("%s: %+v\nwant %+v", c.name, got, want)
		}
		if _, err := n.Way(Flow{From: 0, To: 2}); (err == nil) != (c.why == Detour) || err != nil && !errors.Is(err, ErrNoWay) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	if got := slices.Collect(network(t, fatTree(3, 2, 2).Parts).Faults()); len(got) > 0 {
		t.Errorf("a whole one: %v", got)
	}
	// The terminal that is meant is not among the senders, and what no cable joins has no least.
	b := &build{}
	b.add("x", 2, "1")
	b.add("y", 1, "1")
	b.route("x", 1, 2)
	got := slices.Collect(network(t, b.Parts).Faults())
	want := []Fault{
		{"x", 1, "t0", 1, Unreachable, End{"x", NoPort}, 0, 1},
		{"y", 1, "t0", 1, Unreachable, End{"y", NoPort}, 0, 0},
		{"y", 1, "t1", 2, Unreachable, End{"y", NoPort}, 0, 0},
		{"x", 2, "t2", 3, Unreachable, End{"x", NoPort}, 0, 0},
	}
	if !slices.Equal(got, want) {
		t.Errorf("two pieces: %+v", got)
	}
}

// A way that leaves the shortest for a switch that is just as far goes wrong there.
func TestDetourAtTheSameDistance(t *testing.T) {
	b := around(3)
	b.route("r0", 2, 2)
	want := Fault{From: "r0", Terminals: 1, To: "t2", LID: 3, Why: Detour, At: End{"r0", 2}, Switches: 3, Least: 2}
	if got := slices.Collect(network(t, b.Parts).Faults()); !slices.Equal(got, []Fault{want}) {
		t.Errorf("%+v", got)
	}
}

// A loop is found from a tail of any length, and the port that is named is in it.
func TestLoops(t *testing.T) {
	for tail := range 7 {
		for size := 2; size < 9; size++ {
			b := ring(size)
			for i := range tail {
				b.add(string(rune('a'+i)), 0, "1")
			}
			b.add("start", 1, "1")
			names := []string{"start"}
			for i := range tail {
				names = append(names, string(rune('a'+i)))
			}
			b.add("goal", 1, "1")
			for i, name := range names {
				to := "r0"
				if i+1 < len(names) {
					to = names[i+1]
				}
				if to == "r0" {
					b.used[to] = 3
				}
				b.join(name, to, "1")
				b.route(name, size+1, b.used[name])
			}
			for i := range size {
				b.route(b.Switches[i].Name, size+1, 2)
			}
			_, at, why := network(t, b.Parts).walk(nil, int32(b.at["start"]), uint16(size+2))
			if why != Loop || at.Node[0] != 'r' || at.Port != 2 {
				t.Fatalf("a tail of %d and a loop of %d: %v, %v", tail, size, at, why)
			}
		}
	}
}

func TestInput(t *testing.T) {
	for name, spoil := range map[string]func(*Parts){
		"a name twice":              func(p *Parts) { p.Switches[1].Name = "l0" },
		"two terminals of a name":   func(p *Parts) { p.Terminals[1].Name = "t0" },
		"a terminal like a switch":  func(p *Parts) { p.Terminals[0].Name = "l0" },
		"no name":                   func(p *Parts) { p.Switches = append(p.Switches, Switch{}) },
		"LID 0":                     func(p *Parts) { p.Terminals[0].LID = 0 },
		"a LID twice":               func(p *Parts) { p.Terminals[0].LID = 2 },
		"a LID in the LMC's":        func(p *Parts) { p.Terminals[0].LMC = 1 },
		"an LMC of 8":               func(p *Parts) { p.Terminals[3].LMC = 8 },
		"a multicast LID":           func(p *Parts) { p.Terminals[0].LID = MaxLID + 1 },
		"LIDs up to multicast":      func(p *Parts) { p.Terminals[0].LID, p.Terminals[0].LMC = MaxLID, 1 },
		"a switch with that LID":    func(p *Parts) { p.Switches[0].LID = 1 },
		"two switches with one LID": func(p *Parts) { p.Switches[0].LID, p.Switches[1].LID = 9, 9 },
		"a cable to nobody":         func(p *Parts) { p.Cables[0].B.Node = "x" },
		"port 0":                    func(p *Parts) { p.Cables[0].A.Port = 0 },
		"port 255":                  func(p *Parts) { p.Cables[0].A.Port = 255 },
		"a port twice":              func(p *Parts) { p.Cables[0].A.Port = 2 },
		"a terminal without":        func(p *Parts) { p.Cables = p.Cables[1:] },
		"a terminal with two":       func(p *Parts) { p.Cables = append(p.Cables, Cable{End{"l0", 9}, End{"t0", 2}, q("1")}) },
		"two terminals joined":      func(p *Parts) { p.Cables = append(p.Cables, Cable{End{"t1", 9}, End{"t0", 2}, q("1")}) },
		"a cable back to itself":    func(p *Parts) { p.Cables = append(p.Cables, Cable{End{"s0", 8}, End{"s0", 9}, q("1")}) },
		"no rate":                   func(p *Parts) { p.Cables[0].Rate = nil },
		"rate 0":                    func(p *Parts) { p.Cables[0].Rate = new(big.Rat) },
	} {
		p := fatTree(2, 2, 2).Parts
		spoil(&p)
		if _, err := New(p); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Two subnets number their LIDs alike.
	p := fatTree(2, 2, 2).Parts
	p.Terminals[3].LID = 1
	if _, err := New(p); err == nil || !strings.Contains(err.Error(), `LID 1 is at "t0" and "t3"`) {
		t.Errorf("a LID twice: %v", err)
	}
	p = fatTree(2, 2, 2).Parts
	p.Switches = make([]Switch, MaxSwitches+1)
	if _, err := New(p); !errors.Is(err, ErrSize) {
		t.Errorf("too many switches: %v", err)
	}
}

func TestFabric(t *testing.T) {
	b := fatTree(2, 2, 2)
	for i, level := range []int{1, 1, 2, 2} {
		b.Switches[i].Level = level
	}
	b.Cables[len(b.Cables)-1].Rate = q("1/2")
	n := network(t, b.Parts)
	for _, c := range []struct {
		terminals []int
		want      string
	}{{nil, "3/4"}, {[]int{0, 2}, "1"}} {
		f, err := n.Fabric(c.terminals...)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := f.Throughput(1); err != nil || !reflect.DeepEqual(got.High, q(c.want)) {
			t.Errorf("terminals %v: %+v, %v", c.terminals, got, err)
		}
	}
	if _, err := n.Fabric(4); !errors.Is(err, ErrInput) {
		t.Error(err)
	}
}
