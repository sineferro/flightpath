// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"errors"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func TestNewRefuses(t *testing.T) {
	huge := new(big.Rat).SetInt64(1 << 62)
	for name, c := range map[string]struct {
		change func(*Parts)
		want   error
	}{
		"a switch twice":          {func(p *Parts) { p.Switches[1].Name = "l1" }, ErrInput},
		"a switch without a name": {func(p *Parts) { p.Switches[0].Name = "" }, ErrInput},
		"a level below 0":         {func(p *Parts) { p.Switches[0].Level = -1 }, ErrInput},
		"a level too high":        {func(p *Parts) { p.Switches[0].Level = MaxLevel + 1 }, ErrInput},
		"a terminal twice":        {func(p *Parts) { p.Terminals[1].Name = "l1-t0" }, ErrInput},
		"a terminal nowhere":      {func(p *Parts) { p.Terminals[1].Switch = "x" }, ErrInput},
		"a terminal, no name":     {func(p *Parts) { p.Terminals[1].Name = "" }, ErrInput},
		"a link to nowhere":       {func(p *Parts) { p.Links[0].B = "x" }, ErrInput},
		"a link from nowhere":     {func(p *Parts) { p.Links[0].A = "x" }, ErrInput},
		"a link to itself":        {func(p *Parts) { p.Links[0].B = p.Links[0].A }, ErrInput},
		"no rate":                 {func(p *Parts) { p.Links[0].Rate = nil }, ErrInput},
		"a rate of 0":             {func(p *Parts) { p.Links[0].Rate = new(big.Rat) }, ErrInput},
		"a rate below 0":          {func(p *Parts) { p.Terminals[0].Rate = q("-1") }, ErrInput},
		"no ports of a kind":      {func(p *Parts) { p.Switches[0].Ports = []Ports{{0, one, false}} }, ErrInput},
		"too few ports":           {func(p *Parts) { p.Switches[0].Ports = []Ports{{3, one, false}} }, ErrInput},
		"ports that are too slow": {func(p *Parts) {
			p.Switches[0].Ports = []Ports{{3, one, false}, {4, q("1/2"), false}}
		}, ErrInput},
		"rates that are too much": {func(p *Parts) { p.Links[0].Rate = huge }, ErrSize},
		"a rate that is too fine": {func(p *Parts) { p.Links[0].Rate = new(big.Rat).Inv(huge) }, ErrSize},
		"a rate of many digits":   {func(p *Parts) { p.Links[0].Rate = q("1" + strings.Repeat("0", 30)) }, ErrSize},
		"no common unit": {func(p *Parts) {
			p.Links[0].Rate, p.Links[1].Rate = q("1/4294967291"), q("1/4294967279")
		}, ErrSize},
		"too many switches":  {func(p *Parts) { p.Switches = make([]Switch, MaxSwitches+1) }, ErrSize},
		"too many terminals": {func(p *Parts) { p.Terminals = make([]Terminal, MaxTerminals+1) }, ErrSize},
		"too many links":     {func(p *Parts) { p.Links = make([]Link, MaxLinks+1) }, ErrSize},
	} {
		t.Run(name, func(t *testing.T) {
			p := alike(times(2, 2), 1, 1)
			c.change(&p)
			if f, err := New(p); !errors.Is(err, c.want) || f != nil {
				t.Errorf("%v, want %v", err, c.want)
			}
		})
	}
}

func TestWhatIsNotThere(t *testing.T) {
	empty := build(t, Parts{})
	alone := build(t, alike([]int{1, 0}, 1))
	for what, err := range map[string]error{
		"tiers of nothing":       second(empty.Tiers()),
		"radix of no switch":     second(alone.Radix("x")),
		"blocking of no switch":  second(alone.Blocking("x")),
		"flow of no terminal":    second(alone.Flow(AnyWay, []string{"x"}, nil)),
		"radix that nobody told": second(alone.Radix("l1")),
		"blocking of a spine":    second(alone.Blocking("s1")),
		"flow to nothing":        second(alone.Flow(AnyWay, []string{"l1-t0"}, nil)),
		"flow to itself":         second(alone.Flow(AnyWay, []string{"l1-t0"}, []string{"l1-t0"})),
		"throughput of one":      second(alone.Throughput(AnyWay)),
		"bisection of one":       second(alone.Bisection(AnyWay)),
		"bisection of all, one":  second(alone.BisectionOfAll()),
	} {
		want := ErrNoTerminals
		switch {
		case strings.Contains(what, " no "):
			want = ErrUnknown
		case strings.HasPrefix(what, "tiers"), strings.HasPrefix(what, "radix"):
			want = ErrNotTold
		case strings.Contains(what, "spine"):
			want = ErrLevels
		case strings.HasSuffix(what, "itself"):
			want = ErrInput
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
	}
	if h, err := alone.Hops(AnyWay); err != nil || len(h.Pairs) != 0 {
		t.Errorf("hops of one: %+v, %v", h, err)
	} else if _, err := h.Largest(); !errors.Is(err, ErrNoTerminals) {
		t.Errorf("largest hop count of one: %v", err)
	}
	if _, err := empty.FatTree(); !errors.Is(err, ErrNotTold) {
		t.Errorf("the shape of nothing: %v", err)
	}
	// A terminal whose own cable is down sends nothing and is cut off.
	p := alike([]int{1, 1}, 1)
	p.Terminals[1].Down = true
	f := build(t, p)
	if _, err := f.Throughput(UpDown); !errors.Is(err, ErrNoTerminals) {
		t.Errorf("throughput: %v", err)
	}
	if h, err := f.Hops(UpDown); err != nil || h.CutOff != 1 {
		t.Errorf("hops: %+v, %v", h, err)
	}
	if got := f.Islands(); !reflect.DeepEqual(got, [][]string{{"l1-t0"}, {"l2-t0"}}) {
		t.Errorf("islands: %v", got)
	}
}

func TestIslandsByLength(t *testing.T) {
	f := build(t, leafSpine([]int{1, 2, 1}, [][]int{{1, 0}, {0, 1}, {0, 1}}))
	if got := f.Islands(); !reflect.DeepEqual(got, [][]string{{"l2-t0", "l2-t1", "l3-t0"}, {"l1-t0"}}) {
		t.Errorf("islands: %v", got)
	}
}

func TestUnknownLevel(t *testing.T) {
	p := alike(times(2, 2), 1, 1)
	p.Switches[3].Level = 0
	f := build(t, p)
	for what, err := range map[string]error{
		"blocking": second(f.Blocking("l1")), "throughput": second(f.Throughput(UpDown)), "shape": second(f.FatTree()),
	} {
		if !errors.Is(err, ErrLevels) || !strings.Contains(err.Error(), `"s2"`) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := f.Tiers(); !errors.Is(err, ErrNotTold) || !strings.Contains(err.Error(), `"s2"`) {
		t.Errorf("tiers: %v", err)
	}
	// By any way no level is needed, and nothing proves the shape: the bounds still meet here.
	b, err := f.Throughput(AnyWay)
	bracket(t, "throughput", b.Bracket, err, "1")
}

func TestRadixAndBlocking(t *testing.T) {
	p := alike([]int{4, 2}, 1, 1)
	p.Links[0].Rate, p.Links[1].Rate = q("4"), q("4")
	p.Switches[0].Ports = []Ports{{2, q("4"), false}, {3, one, false}, {3, one, false}}
	p.Switches[1].Ports = []Ports{{4, one, false}, {5, one, true}}
	f := build(t, p)
	got, err := f.Radix("l1")
	if err != nil || len(got) != 2 || got[0].Count != 6 || got[0].Rate.Cmp(one) != 0 ||
		got[1].Count != 2 || got[1].Rate.Cmp(q("4")) != 0 {
		t.Errorf("radix: %v, %v", got, err)
	}
	for leaf, want := range map[string]string{"l1": "1/2", "l2": "1"} {
		b, err := f.Blocking(leaf)
		if err != nil {
			t.Fatal(err)
		}
		same(t, leaf, b, want)
	}
	p.Links[0].Down, p.Terminals[0].Down = true, true
	f = build(t, p)
	b, err := f.Blocking("l1")
	if err != nil {
		t.Fatal(err)
	}
	same(t, "with a cable down", b, "3/4")
	p.Links[1].Down = true
	if _, err := build(t, p).Blocking("l1"); !errors.Is(err, ErrNoUplink) {
		t.Errorf("without a cable up: %v", err)
	}
}

func TestFit(t *testing.T) {
	have := []ports{{rate: 1, count: 2}, {rate: 4, count: 1}, {rate: 8, count: 1}}
	for _, c := range []struct {
		cables []int64
		want   bool
	}{{[]int64{1, 3}, true}, {[]int64{8, 1, 1, 1}, true}, {[]int64{5, 5}, false}, {[]int64{4, 4}, true}} {
		if got := fit(have, c.cables); got != c.want {
			t.Errorf("%v fit: %v", c.cables, got)
		}
	}
}

func TestLanes(t *testing.T) {
	for name, c := range map[string]struct{ signalling, code, data string }{ // the code is the part of the bits that are data
		"SDR": {"2.5", "8/10", "2"}, "DDR": {"5", "8/10", "4"}, "QDR": {"10", "8/10", "8"},
		"FDR10": {"10.3125", "64/66", "10"}, "FDR": {"14.0625", "64/66", "150/11"}, "EDR": {"25.78125", "64/66", "25"},
		"HDR": {"53.125", "131584/139808", "50"}, "NDR": {"106.25", "131584/139808", "100"},
		"XDR":         {"212.5", "131584/139808", "200"}, // 256*514 of 257*544
		"Ethernet 10": {"10.3125", "64/66", "10"}, "Ethernet 25": {"25.78125", "64/66", "25"},
		"Ethernet 50": {"53.125", "131584/139808", "50"}, "Ethernet 100": {"106.25", "131584/139808", "100"},
	} {
		rate, err := LaneRate(name)
		if err != nil {
			t.Fatal(err)
		}
		same(t, name, rate, c.data)
		same(t, name+", what coding leaves", new(big.Rat).Mul(q(c.signalling), q(c.code)), c.data)
	}
	if len(lanes) != 13 {
		t.Errorf("%d technologies", len(lanes))
	}
	if _, err := LaneRate("QSFP"); !errors.Is(err, ErrUnknown) {
		t.Errorf("an unknown technology: %v", err)
	}
}

func TestUnit(t *testing.T) {
	p := alike([]int{1, 1}, 1)
	p.Links[0].Rate, p.Terminals[0].Rate = q("3/2"), q("5/2")
	same(t, "the unit of 1, 3/2 and 5/2", build(t, p).Unit(), "1/2")
}
