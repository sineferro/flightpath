// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
)

var one = big.NewRat(1, 1)

// sound holds that no port has two cables, that every one is there, and the counts that a plan promised.
func sound(t *testing.T, what string, n *Network, switches, cables int) {
	t.Helper()
	if err := (&Design{Network: n}).check(); err != nil {
		t.Errorf("%s: %v", what, err)
	}
	if len(n.Switches) != switches || len(n.Cables) != cables {
		t.Errorf("%s: %d switches and %d cables, planned were %d and %d", what, len(n.Switches), len(n.Cables), switches, cables)
	}
}

// judged reads a plane by package topology.
func judged(t *testing.T, what string, n *Network, plane int) (f *topology.Fabric, blocking *big.Rat, through topology.Bracket) {
	t.Helper()
	f, err := topology.New(n.Plane(plane, one))
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if len(f.Islands()) > 1 {
		t.Errorf("%s: in %d parts", what, len(f.Islands()))
	}
	got, err := f.Throughput(topology.UpDown)
	if err != nil {
		t.Errorf("%s: %v", what, err)
	}
	blocking = new(big.Rat)
	for _, s := range n.Switches {
		if s.Level == 1 && s.Plane == plane {
			b, err := f.Blocking(s.Name)
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if b.Cmp(blocking) > 0 {
				blocking = b
			}
		}
	}
	return f, blocking, got.Bracket
}

func aligned(t *testing.T, what string, n *Network, w rails.Want, group int) {
	t.Helper()
	if w.Hosts < 2 || group < 2 {
		return // no two hosts to compare
	}
	a, err := rails.Cabled(n.Rails())
	if err != nil || a.Word != rails.Yes || a.Kind != rails.Optimized || len(a.Groups) != (w.Hosts+group-1)/group {
		t.Errorf("%s: %+v, %v", what, a, err)
	}
	for _, set := range a.Sets {
		if len(set) != w.OnLeaf {
			t.Errorf("%s: %v share a leaf", what, a.Sets)
		}
	}
}

func holdTwo(t *testing.T, w rails.Want, p rails.Plan) {
	t.Helper()
	what := fmt.Sprintf("%+v as %+v", w, p)
	n := Two(w, p)
	sound(t, what, n, p.Switches, p.Cables)
	for q := range max(w.Planes, 1) {
		f, blocking, through := judged(t, what, n, q+1)
		if exact, is := through.Exact(); !is || exact.Cmp(p.Throughput) != 0 {
			t.Errorf("%s: throughput %+v", what, through)
		}
		if w.Hosts >= p.Group && blocking.Cmp(p.Blocking) != 0 || blocking.Cmp(p.Blocking) > 0 {
			t.Errorf("%s: blocking factor %v", what, blocking)
		}
		if tree, _ := f.FatTree(); w.Equal && !tree.Proved {
			t.Errorf("%s: %+v", what, tree)
		}
	}
	aligned(t, what, n, w, p.Group)
}

func holdThree(t *testing.T, w rails.Want, pod int, p rails.Pods) {
	t.Helper()
	what := fmt.Sprintf("%+v in pods of %d as %+v", w, pod, p)
	n := Three(w, pod, p)
	sound(t, what, n, p.Switches, p.Cables)
	for q := range max(w.Planes, 1) {
		f, blocking, through := judged(t, what, n, q+1)
		if exact, is := through.Exact(); !is || exact.Cmp(one) != 0 {
			t.Errorf("%s: throughput %+v", what, through)
		}
		if blocking.Cmp(one) > 0 {
			t.Errorf("%s: blocking factor %v", what, blocking)
		}
		if tree, _ := f.FatTree(); !tree.Proved {
			t.Errorf("%s: %+v", what, tree)
		}
	}
	aligned(t, what, n, w, min(w.Group, w.Radix/2/w.OnLeaf))
}

func holdDragonfly(t *testing.T, d dragonfly.Design) {
	t.Helper()
	what := fmt.Sprintf("%+v", d)
	want, err := d.Figures()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	n, err := Dragonfly(d, want.Radix)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	sound(t, what, n, int(want.Switches), int(want.Terminals+want.Local+want.Global))
	got, err := dragonfly.Read(n.Plane(1, one), n.Groups())
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if got.Plus != (d.Spines > 0) || len(got.Groups) != d.Groups || got.Terminals != d.Terminals || got.Routers != d.Routers ||
		got.Spines != d.Spines || got.Trunk != d.Trunk || got.Least != want.Between || got.Most != want.Between {
		t.Errorf("%s: read as %+v", what, got.Shape)
	}
	carriers := cmp.Or(d.Spines, d.Routers)
	even := want.Between*(d.Groups-1)%carriers == 0
	if !got.Whole() {
		t.Errorf("%s: %v", what, got.Misfits)
	}
	blocking, err := got.Blocking()
	if err != nil || blocking.Local.Cmp(want.Blocking.Local) != 0 || blocking.Global.Cmp(want.Blocking.Global) != 0 {
		t.Errorf("%s: blocking factors %v and %v, %v", what, blocking.Local, blocking.Global, err)
	}
	through, err := got.Throughput()
	if err != nil || through.Low == nil || through.High.Cmp(want.Throughput.High) > 0 ||
		even && through.Low.Cmp(want.Throughput.Low) < 0 {
		t.Errorf("%s: throughput %+v, planned %+v, %v", what, through.Bracket, want.Throughput, err)
	}
}

func TestTwo(t *testing.T) {
	for _, w := range []rails.Want{
		{Radix: 8, Rails: 4, Hosts: 8, OnLeaf: 1},
		{Radix: 64, Rails: 8, Hosts: 31, OnLeaf: 1},
		{Radix: 64, Rails: 8, Hosts: 128, OnLeaf: 1, Group: 32},
		{Radix: 64, Rails: 4, Hosts: 136, OnLeaf: 1, Group: 17},
		{Radix: 144, Rails: 8, Hosts: 23, OnLeaf: 4, Blocking: big.NewRat(5, 3)},
		{Radix: 128, Rails: 8, Hosts: 64, OnLeaf: 2, Planes: 2, Group: 32},
		{Radix: 144, Rails: 4, Hosts: 288, OnLeaf: 1, Group: 72},
	} {
		w.Blocking = cmp.Or(w.Blocking, one)
		for _, w.Equal = range []bool{false, true} {
			p, err := rails.Two(w)
			if err != nil {
				t.Fatalf("%+v: %v", w, err)
			}
			holdTwo(t, w, p)
		}
	}
}

// The ports that are kept for others are for hosts, and no cable is in them.
func TestOthers(t *testing.T) {
	w := rails.Want{Radix: 8, Rails: 2, Hosts: 6, Blocking: one, OnLeaf: 1, Group: 3, Others: 1}
	p, err := rails.Two(w)
	if err != nil {
		t.Fatal(err)
	}
	n := Two(w, p)
	sound(t, "with others", n, p.Switches, p.Cables)
	if n.Switches[0].Hosts != 4 || slices.ContainsFunc(n.Cables, func(c Cable) bool { return c.B == End{"leaf-1", 4} }) {
		t.Errorf("%+v", n)
	}
}

func TestThree(t *testing.T) {
	for _, c := range []struct {
		w   rails.Want
		pod int
	}{
		{rails.Want{Radix: 64, Rails: 4, Hosts: 288, OnLeaf: 1, Group: 18}, 8},
		{rails.Want{Radix: 8, Rails: 2, Hosts: 30, OnLeaf: 1, Group: 4}, 3},
		{rails.Want{Radix: 8, Rails: 4, Hosts: 13, OnLeaf: 2, Group: 2, Planes: 2}, 4},
	} {
		c.w.Blocking = one
		p, err := rails.Three(c.w, c.pod)
		if err != nil {
			t.Fatalf("%+v: %v", c.w, err)
		}
		holdThree(t, c.w, c.pod, p)
	}
	// The DGX SuperPOD GB200 of two units as it is printed, which has no cables up to spare.
	w := rails.Want{Radix: 64, Rails: 4, Hosts: 288, Blocking: one, OnLeaf: 1, Group: 18}
	holdThree(t, w, 8, rails.Pods{Leaves: 64, Pods: 8, Up: 18, Trunk: 3, Middles: 6, MiddleUp: 24, CoreTrunk: 8, Cores: 18,
		Switches: 64 + 48 + 18, Cables: 3 * 1152})
}

func TestDragonfly(t *testing.T) {
	t.Parallel()
	for _, d := range []dragonfly.Design{
		{Groups: 9, Routers: 4, Terminals: 2, Trunk: 1, Global: 2},
		{Groups: 3, Routers: 2, Terminals: 1, Trunk: 1, Global: 2},
		{Groups: 5, Routers: 4, Terminals: 2, Trunk: 2, Global: 2},            // two cables between two groups
		{Groups: 8, Routers: 4, Terminals: 2, Trunk: 1, Global: 2},            // a port of each group stays over
		{Groups: 5, Routers: 2, Spines: 2, Terminals: 2, Trunk: 1, Global: 2}, // the largest with spines
		{Groups: 4, Routers: 6, Spines: 3, Terminals: 3, Trunk: 2, Global: 5}, // more leaves than spines, trunks
		{Groups: 33, Routers: 8, Terminals: 4, Trunk: 1, Global: 4},           // balanced
	} {
		holdDragonfly(t, d)
	}
}

const anyPlans = uint64(600)

// Any parameters: the cables that are laid are worth what the plan says.
func TestAnyPlan(t *testing.T) {
	t.Parallel()
	var two, three, flies, planes atomic.Int64
	t.Cleanup(func() {
		t.Logf("%d of two tiers, %d of three, %d dragonflies", two.Load(), three.Load(), flies.Load())
		if two.Load() < 150 || three.Load() < 50 || flies.Load() < 300 || planes.Load() < 50 {
			t.Errorf("only %d of two tiers, %d of three, %d dragonflies, %d with planes", two.Load(), three.Load(), flies.Load(),
				planes.Load())
		}
	})
	inParts(t, anyPlans, func(t *testing.T, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 7))
		w := rails.Want{Radix: 4 + r.IntN(45), Rails: 2 + r.IntN(7), Hosts: 1 + r.IntN(90), OnLeaf: 1 + r.IntN(2),
			Blocking: big.NewRat(1+r.Int64N(4), 1+r.Int64N(3)), Planes: r.IntN(4), Equal: r.IntN(2) == 0}
		if r.IntN(2) == 0 {
			w.Group = 1 + r.IntN(20)
		}
		if p, err := rails.Two(w); err == nil {
			two.Add(1)
			planes.Add(int64(min(w.Planes/2, 1)))
			holdTwo(t, w, p)
		}
		w.Radix, w.Blocking, w.Equal, w.Group = 4+r.IntN(13), one, false, 1+r.IntN(6)
		pod := 1 + r.IntN(6)
		if p, err := rails.Three(w, pod); err == nil {
			three.Add(1)
			holdThree(t, w, pod, p)
		}
		d := dragonfly.Design{Groups: 2 + r.IntN(12), Routers: 2 + r.IntN(6), Spines: r.IntN(2) * (1 + r.IntN(5)),
			Terminals: 1 + r.IntN(5), Trunk: 1 + r.IntN(3), Global: 1 + r.IntN(6)}
		if _, err := d.Figures(); err == nil {
			flies.Add(1)
			holdDragonfly(t, d)
		} else if !errors.Is(err, topology.ErrInput) {
			t.Errorf("%+v: %v", d, err)
		}
		if t.Failed() {
			t.Fatalf("seed %d", seed)
		}
	})
}

// inParts does f for each seed below n, several at a time.
func inParts(t *testing.T, n uint64, f func(t *testing.T, seed uint64)) {
	const parts = 8
	for part := range uint64(parts) {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			for seed := part; seed < n; seed += parts {
				f(t, seed)
			}
		})
	}
}
