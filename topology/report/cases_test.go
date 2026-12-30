// SPDX-License-Identifier: Apache-2.0

package report

import (
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"
)

// Each case changes a file that is right, by pairs of old and new text, or what is told of it, and has the lines that are to be
// there, whole but for their end.
func TestLines(t *testing.T) {
	const (
		wanted = "rails: 4\n"
		card1  = `{a: "host-{1..4}/hca0", b: "leaf-1/p{1..4}"}`
		card2  = `{a: "host-{1..4}/hca1", b: "leaf-2/p{1..4}"}`
		groupB = `{a: "host-{5..8}/hca0", b: "leaf-5/p{1..4}"}`
		up5    = `{a: "leaf-{1..8}/p5", b: "spine-1/p{1..8}"}`
		up6    = `{a: "leaf-{1..8}/p6", b: "spine-2/p{1..8}"}`
		up7    = `  - {a: "leaf-{1..8}/p7", b: "spine-3/p{1..8}"}` + "\n"
		up8    = `  - {a: "leaf-{1..8}/p8", b: "spine-4/p{1..8}"}` + "\n"
		leaves = `"leaf-{1..8}": {level: 1, plane: 1, ports: 8, hosts: 4}`
	)
	switchCalled := func(told *Told, name string) *Switch {
		return &told.Switches[slices.IndexFunc(told.Switches, func(s Switch) bool { return s.Name == name })]
	}
	down := func(told *Told, end, why string) {
		told.Now = true
		for i, c := range told.Cables {
			if c.A == end || c.B == end || strings.HasPrefix(c.A, end+"/") || strings.HasPrefix(c.B, end+"/") {
				told.Cables[i].Down = why
			}
		}
	}
	for _, c := range []struct {
		name string
		but  []string
		told func(*Told)
		want []string
	}{
		{"as made", nil, nil, []string{"compute: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as the file has it\n",
			"radix|8 (4 of 400 Gb/s for hosts, 4 of 400 Gb/s): leaf-1, leaf-2, leaf-3, leaf-4 and 4 more 8 (8 of 400 Gb/s): " +
				"spine-1, spine-2, spine-3, spine-4\n",
			"blocking factor|1:1\n", "worst-case throughput|1\n",
			"hop count|1 switch between 48 pairs, 3 switches between 448 pairs\n", "bisection, one way|6400 Gb/s\n",
			"bisection (Dally), both ways|12800 Gb/s\n", "ways|up and then down; any for bisection (Dally)\n",
			"rail-optimized|yes: 4 rails, 1 on a leaf, 2 groups of 4 48 of 48 pairs and 8 of 8 hosts are right\n",
			"cables down|nothing\n", "cut off|nothing\n", "does not fit|nothing\n",
			"intended|shape fat-tree: yes blocking factor 1:1: yes rails 4: yes\n"}},
		{"ports for hosts not told", nil, func(told *Told) {
			for i := range told.Switches[:8] {
				for j := range told.Switches[i].Ports {
					told.Switches[i].Ports[j].Joins = Any
				}
			}
		}, []string{"blocking factor|1:1 for the hosts attached with all ports for hosts in use it cannot be told without " +
			"switches.leaf-1.joins\n", "worst-case throughput|1 for the hosts attached\n",
			"intended|shape fat-tree: yes blocking factor 1:1: cannot be told without switches.leaf-1.joins rails 4: yes\n"}},
		{"a level not told", nil, func(told *Told) { switchCalled(told, "leaf-2").Level = 0 }, []string{
			"worst-case throughput|1 for the hosts attached\n", "ways|any, as the levels do not give an up and a down: switch ",
			"rail-optimized|cannot be told without switches.leaf-2.level\n",
			"intended|shape fat-tree: cannot be told without switches.leaf-2.level "}},
		{"no level told", nil, func(told *Told) {
			for i := range told.Switches {
				told.Switches[i].Level = 0
			}
		}, []string{"does not fit|nothing\n", "intended|shape fat-tree: cannot be told without switches.leaf-1.level "}},
		{"ports of which some may join either", nil, func(told *Told) {
			for _, s := range told.Switches {
				for i := range s.Ports {
					if s.Ports[i].Joins == Switches {
						s.Ports[i].Joins = Any
					}
				}
			}
		}, []string{"blocking factor|1:1\n", "intended|shape fat-tree: yes blocking factor 1:1: yes rails 4: yes\n"}},
		{"a spine with a port for a host", nil, func(told *Told) {
			spine := switchCalled(told, "spine-1")
			spine.Ports = append(spine.Ports, SwitchPort{Port{"spine-1/p9", "", "NDR", 4}, Hosts})
		}, []string{"blocking factor|1:1\n", "bisection, one way|6400 Gb/s\n"}},
		{"nothing can be told", nil, func(told *Told) { told.Needs = "a.key" }, []string{
			"blocking factor|cannot be told without a.key\n", "ways|cannot be told without a.key\n",
			"rail-optimized|cannot be told without a.key\n",
			"does not fit|cannot be told without a.key\n", "intended|shape fat-tree: cannot be told without a.key "}},
		{"half of the cables up", []string{up7, "", up8, ""}, nil, []string{"blocking factor|2:1\n",
			"worst-case throughput|1/2 at leaf-1\n", "bisection, one way|3200 Gb/s\n",
			"does not fit|no cable down: spine-3, spine-4\n",
			"intended|shape fat-tree: no blocking factor 1:1: no rails 4: yes\n"}},
		{"cables that are missing", []string{groupB, "{a: host-5/hca0, b: leaf-5/p1}"}, nil, []string{
			"blocking factor|1:1 with all ports for hosts in use 1:1 at leaf-1, leaf-2, leaf-3, leaf-4 and 3 more for the",
			"bisection, one way|6400 Gb/s with all ports for hosts in use 5600 Gb/s for the hosts attached\n",
			"rail-optimized|no: 3 adapter ports without a cable that works 42 of 48 pairs and 5 of 8 hosts are right\n",
			"cut off|3 adapter ports without a cable: host-6/hca0, host-7/hca0, host-8/hca0\n",
			"does not fit|3 adapter ports without a cable that works: host-6/hca0, host-7/hca0, host-8/hca0\n"}},
		{"a rail not told", []string{"{rail: 3, plane", "{plane"}, nil, []string{
			"rail-optimized|cannot be told without adapters.3.rail\n", "rails 4: cannot be told without adapters.3.rail\n"}},
		{"no rails and none wanted", []string{"{rail: 1, plane", "{plane", "{rail: 2, plane", "{plane", "{rail: 3, plane",
			"{plane",
			"{rail: 4, plane", "{plane", wanted, ""}, nil, []string{
			"rail-optimized|cannot be told: no adapter is told to have a rail\n",
			"intended|shape fat-tree: yes blocking factor 1:1: yes\n"}},
		{"nothing wanted, and groups found", []string{"shape: fat-tree\nblocking: \"1:1\"\nrails: 4\n", "",
			`{group: "group-1"}`, "{}", `{group: "group-2"}`, "{}"}, nil, []string{
			"rail-optimized|yes: 4 rails, 1 on a leaf, 2 groups of 4 found from the cables 48 of 48 pairs and ",
			"intended|nothing\n"}},
		{"cables crossed, and groups not told", []string{`{group: "group-1"}`, "{}", `{group: "group-2"}`, "{}",
			card1, `{a: "host-{1,2,4}/hca0", b: "leaf-1/p{1,2,4}"}
  - {a: host-3/hca0, b: leaf-2/p3}
  - {a: host-3/hca1, b: leaf-1/p3}`, card2, `{a: "host-{1,2,4}/hca1", b: "leaf-2/p{1,2,4}"}`}, nil, []string{
			"rail-optimized|no: a leaf with other rails for one host than for another, one rail on several leaves no list of " +
				"cables to move: the groups have to be told without hosts.host-1.group\n", "rails 4: no\n"}},
		{"cables crossed", []string{card1, `{a: "host-{1,2,4}/hca0", b: "leaf-1/p{1,2,4}"}
  - {a: host-3/hca0, b: leaf-2/p3}
  - {a: host-3/hca1, b: leaf-1/p3}`, card2, `{a: "host-{1,2,4}/hca1", b: "leaf-2/p{1,2,4}"}`}, nil, []string{
			"rail-optimized|no: 2 cables to move or the cables are right, and the rails told of host-3 are wrong 42 of 48 ",
			"does not fit|2 cables to move: host-3/hca0 from leaf-2 to leaf-1, host-3/hca1 from leaf-1 to leaf-2\n"}},
		{"no two hosts of a group", []string{`"host-{1..4}": {group: "group-1"}`, `"host-{1..4}": {group: "a{1..4}"}`,
			`"host-{5..8}": {group: "group-2"}`, `"host-{5..8}": {group: "b{1..4}"}`}, nil, []string{
			"rail-optimized|cannot be told: no two hosts to compare\n", "rails 4: cannot be told\n"}},
		{"two planes joined", []string{"{rail: 3, plane: 1}", "{rail: 1, plane: 2}", "{rail: 4, plane: 1}", "{rail: 2, plane: 2}",
			wanted, "rails: 2\n", up5, `{a: "leaf-{1,2,5,6}/p5", b: "spine-1/p{1..4}"}`,
			up6, `{a: "leaf-{1,2,5,6}/p6", b: "spine-2/p{1..4}"}`,
			up7, `  - {a: "leaf-{3,4,7,8}/p5", b: "spine-3/p{1..4}"}` + "\n",
			up8, `  - {a: "leaf-{3,4,7,8}/p6", b: "spine-4/p{1..4}"}` + "\n  - {a: leaf-1/p7, b: spine-3/p5}\n"}, nil, []string{
			"rail-optimized|no: two planes joined ", "does not fit|two planes joined: leaf-1/p7 to spine-3/p5 "}},
		{"rail-only wanted", nil, func(told *Told) { told.Want.Shape = RailOnly }, []string{
			"does not fit|leaves not joined as either kind: leaf-1, leaf-2\n", "intended|shape rail-only: no "}},
		{"slower adapters", nil, func(told *Told) {
			for _, h := range told.Hosts {
				for i := range h.Ports {
					h.Ports[i].Technology = "FDR"
				}
			}
		}, []string{"blocking factor|1:1 with all ports for hosts in use 3:22 for the hosts attached\n",
			"bisection, one way|6400 Gb/s with all ports for hosts in use 872.7 (9600/11) Gb/s for the hosts attached\n"}},
		{"NVLink", nil, func(told *Told) {
			*told = toldBy(t, regexp.MustCompile(`hca(\d)`).ReplaceAllString(but(t, example(t), "from hca0 on", "",
				"technology: NDR", "technology: NVLink"), "gpu$1-nvlink0"))
		}, []string{"compute: NVLink, 8 hosts, ",
			"radix|8 (4 of 4 lanes for hosts, 4 of 4 lanes): leaf-1, ", "bisection, one way|64 lanes\n"}},
		{"an adapter for storage on a spine", nil, func(told *Told) {
			spine, port := switchCalled(told, "spine-1"), Port{"spine-1/p9", "", "NDR", 4}
			spine.Ports = append(spine.Ports, SwitchPort{port, Hosts})
			told.Hosts[0].Ports = append(told.Hosts[0].Ports, Adapter{Port{"host-1/hca4", "", "NDR", 4}, NoRail, 1})
			told.Cables = append(told.Cables, Link{Cable: Cable{"host-1/hca4", "spine-1/p9"}})
		}, []string{"65 cables", "blocking factor|1:1\n", "rail-optimized|yes: 4 rails, ",
			"does not fit|a terminal on a switch that is no leaf: spine-1 to host-1/hca4\n"}},
		{"two unlike pieces", []string{up5, `{a: "leaf-{1..4}/p5", b: "spine-1/p{1..4}"}`,
			up6, `{a: "leaf-{1..4}/p6", b: "spine-2/p{1..4}"}`, up7, "",
			up8, `  - {a: "leaf-{5..8}/p8", b: "spine-4/p{5..8}"}` + "\n"}, nil, []string{
			"blocking factor|4:1 at leaf-5, leaf-6, leaf-7, leaf-8\n", "worst-case throughput|1/4 at leaf-5\n",
			"hop count|1 switch between 48 pairs, 3 switches between 192 pairs\n", "bisection, one way|800 Gb/s\n",
			"cut off|2 pieces that no cable joins, "}},
		{"switches of one level", []string{up5, `{a: "leaf-{3..8}/p5", b: "spine-1/p{3..8}"}` +
			"\n  - {a: leaf-1/p5, b: leaf-2/p5}"},
			nil, []string{"blocking factor|4:3 at leaf-1, leaf-2\n",
				"worst-case throughput|at least 1/4, at most 7/8 at leaf-1, leaf-2, leaf-3, leaf-4 (from below by the largest " +
					"channel load with traffic spread over shortest",
				"does not fit|a cable between switches of one level: leaf-1/p5 to leaf-2/p5\n", "intended|shape fat-tree: no "}},
		{"ports taken by others", []string{up5, `{a: "leaf-{3..8}/p5", b: "spine-1/p{3..8}"}` +
			"\n  - {a: leaf-2/p4, b: spine-1/p1}",
			card2, `{a: "host-{1..4}/hca1", b: "leaf-2/p{1..3,5}"}`}, nil, []string{
			"does not fit|a host at a port that is for switches: host-4/hca1 to leaf-2/p5 " +
				"a switch at a port that is for hosts: leaf-2/p4 to spine-1/p1 "}},
		{"a spine at a port for a host", []string{up5,
			`{a: "leaf-{2..8}/p5", b: "spine-1/p{2..8}"}` + "\n  - {a: leaf-1/p4, b: spine-1/p1}",
			card1, `{a: "host-{1..3}/hca0", b: "leaf-1/p{1..3}"}`}, nil, []string{
			"blocking factor|1:1 at leaf-2, leaf-3, leaf-4, leaf-5 and 3 more\n",
			"a switch at a port that is for hosts: leaf-1/p4 to spine-1/p1\n"}},
		{"a leaf of which no cable is in", []string{up5, strings.ReplaceAll(up5, "8}", "7}"), up6, strings.ReplaceAll(up6, "8}",
			"7}"),
			up7, strings.ReplaceAll(up7, "8}", "7}"), up8, strings.ReplaceAll(up8, "8}", "7}"),
			`  - {a: "host-{5..8}/hca3", b: "leaf-8/p{1..4}"}` + "\n", ""}, nil, []string{
			"worst-case throughput|1 with all ports for hosts in use, in 2 pieces 1 for the hosts attached\n",
			"intended|shape fat-tree: no "}},
		{"cables that carry nothing", []string{up5, "{a: leaf-1/p5, b: leaf-1/p6}", up6,
			`{a: "leaf-{2..8}/p6", b: "spine-2/p{2..8}"}`,
			card1 + "\n", "{a: host-3/hca0, b: leaf-1/p1}\n"}, func(told *Told) {
			told.Cables = append(told.Cables, Link{Cable: Cable{"host-1/hca0", "host-2/hca0"}}, Link{Cable: Cable{"host-4/hca0",
				"other/1"}},
				Link{Cable: Cable{"other/2", "other/3"}})
		}, []string{" 55 cables, ",
			"a cable without a switch at either end: host-1/hca0 to host-2/hca0 " +
				"a cable out of the network: host-4/hca0 to other/1"}},
		{"a cable from a switch to itself", []string{up5, "{a: leaf-1/p5, b: leaf-1/p6}",
			up6, `{a: "leaf-{2..8}/p6", b: "spine-2/p{2..8}"}`}, nil, []string{
			"a cable from a switch to itself: leaf-1/p5 to leaf-1/p6"}},
		{"a leaf without a way up", []string{leaves, strings.Replace(leaves, "8", "9", 1), `"host-{5..8}"`, `"host-{5..9}"`,
			"cables:\n", "cables:\n  - {a: host-9/hca0, b: leaf-9/p1}\n"}, nil, []string{
			"blocking factor|none (no cable up: switch \"leaf-9\")\n",
			"cut off|3 adapter ports without a cable: host-9/hca1, host-9/hca2, host-9/hca3 " +
				"2 pieces that no cable joins, of which each " +
				"figure is the worst\n", "intended|shape fat-tree: no blocking factor 1:1: no "}},
		{"a host without a cable", []string{`"host-{5..8}"`, `"host-{5..9}"`}, nil, []string{"compute: InfiniBand NDR, 9 hosts, ",
			"cut off|1 host without any cable: host-9\n",
			"intended|shape fat-tree: cannot be told without a cable of host-9 blocking factor 1:1: no "}},
		{"a cable down", nil, func(told *Told) { down(told, "leaf-1/p5", "pulled") }, []string{
			"compute: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as it is now with 1 down\n",
			"blocking factor|4:3 at leaf-1\n", "worst-case throughput|3/4 at leaf-1\n",
			"bisection, one way|at least 4800 Gb/s, at most ", "rail-optimized|yes: ",
			"cables down|pulled: leaf-1/p5 to spine-1/p1\n", "cut off|nothing\n", "does not fit|nothing\n",
			"intended|shape fat-tree: yes blocking factor 1:1: no rails 4: yes\n"}},
		{"a leaf that is down", nil, func(told *Told) {
			down(told, "leaf-1", "dark")
			switchCalled(told, "leaf-1").Down = true
		}, []string{"rail-optimized|no: a switch that is down 42 of 48 pairs and 4 of 8 hosts are right as cabled yes\n",
			"cut off|no way to most others: host-1/hca0, host-2/hca0, host-3/hca0, host-4/hca0\n",
			"does not fit|a switch that is down: leaf-1\n", "intended|shape fat-tree: yes blocking factor 1:1: no "}},
		{"a dragonfly wanted", nil, func(told *Told) { told.Want.Shape = cabling.Classic }, []string{
			"blocking factor|none (the groups, of which the cables do not show just one division: not told)\n",
			"intended|shape dragonfly: cannot be told without switches.leaf-1.group "}},
		{"one switch", nil, func(told *Told) { *told = made(t, cabling.Ask{Hosts: 8, Radix: 8}) }, []string{
			"blocking factor|none (no switch above the leaves)\n",
			"intended|shape fat-tree: yes blocking factor 1:1: yes\n"}},
		{"nothing at all", nil, func(told *Told) { told.Hosts, told.Switches, told.Cables = nil, nil, nil }, []string{
			"compute: InfiniBand NDR, 0 hosts, 0 switches, 0 cables, as the file has it\n",
			"cut off|cannot be told without a switch of it\n",
			"intended|shape fat-tree: cannot be told without a switch of it "}},
	} {
		t.Run(c.name, func(t *testing.T) {
			told := toldBy(t, but(t, example(t), c.but...))
			if c.told != nil {
				c.told(&told)
			}
			r := reported(t, told)
			hold(t, r.text(t), c.want...)
			wordsOnly(t, r)
			_, intended, _ := strings.Cut(r.text(t), "\n  intended ")
			if met := !strings.Contains(intended, ": no") && !strings.Contains(intended, "cannot be told"); r.Met() != met {
				t.Errorf("met is %v with %s", r.Met(), intended)
			}
		})
	}
}

func made(t *testing.T, a cabling.Ask) Told {
	t.Helper()
	d, err := cabling.Make(a)
	if err != nil {
		t.Fatal(err)
	}
	d.Technology, d.Lanes = "Ethernet 100", 1
	return Cabled("net", d)
}

func TestDragonfly(t *testing.T) {
	told := made(t, cabling.Ask{Shape: cabling.Classic, Hosts: 12, Radix: 4, Blocking: big.NewRat(1, 1)})
	whole := reported(t, told)
	hold(t, whole.text(t), "net: Ethernet 100, 12 hosts, ", " in a group, ", " between groups\n", "does not fit|nothing\n",
		"ways|any; one cable between groups at most for the hop count\n",
		"intended|shape dragonfly: yes blocking factor 1:1: yes\n")
	hold(t, whole.text(t), " by the direct cables, ", " by any way, if group-1 alone sends to group-2\n",
		"(from below by twice the bisection one way, ")
	found := made(t, cabling.Ask{Shape: cabling.Classic, Hosts: 72, Radix: 7})
	for i := range found.Switches {
		found.Switches[i].Group = ""
	}
	hold(t, reported(t, found).text(t),
		" by any way, if the group of group-1-router-1 alone sends to the group of group-2-router-1\n")
	figures := whole.Networks[0].Attached
	if twice := new(big.Rat).Mul(figures.Bisection.Low, big.NewRat(2, 1)); figures.BisectionOfAll.Low.Cmp(twice) < 0 {
		t.Errorf("both ways at least %v, and one way %v", figures.BisectionOfAll.Low, figures.Bisection.Low)
	}
	told.Cables = slices.Delete(told.Cables, len(told.Cables)-1, len(told.Cables)) // one between two groups
	const off = "blocking factor 1:1: no, it is 3:2, 3/2 times that, by group-1-router-1\n"
	if text := reported(t, told).text(t); !strings.Contains(text, off) {
		t.Errorf("no %q in\n%s", off, text)
	}
	told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool { return strings.HasPrefix(c.A, "host-") })
	hold(t, reported(t, told).text(t), " with all ports for hosts in use none (fewer than two ports of adapters) for the "+
		"hosts attached\n")
}

// Before there are hosts the blocking factor is that of their ports, whatever the shape.
func TestBlockingWithoutHosts(t *testing.T) {
	for _, shape := range []string{cabling.FatTree, cabling.Classic, cabling.WithSpines} {
		told := made(t, cabling.Ask{Shape: shape, Hosts: 40, Radix: 8, Blocking: big.NewRat(1, 1)})
		told.Hosts = nil
		told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool { return strings.HasPrefix(c.A, "host-") })
		for _, is := range []struct {
			most  *big.Rat
			meets bool
		}{{big.NewRat(1, 1), true}, {big.NewRat(1, 9), false}} {
			told.Want.Blocking = is.most
			if r := reported(t, told); r.Met() != is.meets {
				t.Errorf("%s, at most %v: met is %v\n%s", shape, is.most, r.Met(), r.text(t))
			}
		}
	}
}

// Each plane is a piece by itself, and that is as it was meant to be.
func TestPlanes(t *testing.T) {
	told := made(t, cabling.Ask{Hosts: 8, Rails: 2, Planes: 2, Radix: 8})
	r := reported(t, told)
	if hold(t, r.text(t), "rail-optimized|yes: 2 planes, 2 rails, ", "cut off|2 pieces that no cable joins, ",
		"intended|shape fat-tree: yes blocking factor 1:1: yes rails 2: yes\n"); !r.Met() {
		t.Error("it is not met")
	}
}

func TestNoBlockingFactor(t *testing.T) {
	text := reported(t, made(t, cabling.Ask{Hosts: 8, Radix: 8})).text(t)
	if !strings.HasSuffix(text, " blocking factor 1:1: yes, it is none\n") {
		t.Error(text)
	}
}

// Of several pieces a figure is that of the worst, on both sides, whichever comes first, and pairs that are cut off add up.
func TestWorstPiece(t *testing.T) {
	for _, worse := range []string{"p1-", "p2-"} {
		told := made(t, cabling.Ask{Hosts: 8, Rails: 2, Planes: 2, Radix: 8})
		cut := map[string]bool{}
		for i, c := range told.Cables {
			plane := c.B[:3]
			if host := strings.HasPrefix(c.A, "host-"); host && !cut[plane] || !host && plane == worse && !cut["up"] {
				told.Cables[i].Down = "pulled"
				cut[map[bool]string{true: plane, false: "up"}[host]] = true
			}
		}
		of := reported(t, told).Networks[0].Attached
		if low := of.Throughput.Low; low.Cmp(big.NewRat(5, 6)) != 0 { // the other plane has 1
			t.Errorf("%s: from %v", worse, low)
		}
		if of.Hops.CutOff != 30 { // one of the 16 ports of each plane
			t.Errorf("%s: %d pairs are cut off", worse, of.Hops.CutOff)
		}
	}
}

// A plane with one port alone has no throughput, and those of the others stand.
func TestPlaneWithoutFigures(t *testing.T) {
	for _, plane := range []string{"p1-", "p2-"} {
		told := made(t, cabling.Ask{Hosts: 8, Rails: 2, Planes: 2, Radix: 8})
		left := 1
		told.Cables = slices.DeleteFunc(told.Cables, func(c Link) bool {
			if !strings.HasPrefix(c.A, "host-") || !strings.HasPrefix(c.B, plane) {
				return false
			}
			left--
			return left < 0
		})
		hold(t, reported(t, told).text(t), "worst-case throughput|1\n")
	}
}

func TestRefused(t *testing.T) {
	for name, change := range map[string]func(*Told){
		"of the network": func(told *Told) { told.Technology = "NRD" },
		"of an adapter":  func(told *Told) { told.Hosts[7].Ports[3].Technology = "NRD" },
		"of a switch":    func(told *Told) { told.Switches[11].Ports[7].Technology = "NRD" },
	} {
		told := toldBy(t, example(t))
		change(&told)
		if n, err := Of(told); n != nil || err == nil || !strings.Contains(err.Error(), `"NRD"`) {
			t.Errorf("%s: %v, %v", name, n, err)
		}
	}
}

// A figure is exact text, a list that is empty is there, and what cannot be told has no number.
func TestJSON(t *testing.T) {
	told := toldBy(t, but(t, example(t), `  - {a: "leaf-{1..8}/p7", b: "spine-3/p{1..8}"}`+"\n", ""))
	text, err := json.Marshal(reported(t, told).Networks[0].Full.Blocking)
	if err != nil || string(text) != `{"low":"4/3","high":"4/3"}` {
		t.Errorf("%s, %v", text, err)
	}
	told = toldBy(t, example(t))
	if text, err = json.Marshal(reported(t, told).Networks[0].Intended[1]); err != nil || string(text) !=
		`{"what":"blocking","want":"1:1","is":"yes","found":"1:1","off":"1","unit":"times","cause":null,"passes":true}` {
		t.Errorf("%s, %v", text, err)
	}
	told.Switches[0].Level = 0
	intended := reported(t, told).Networks[0].Intended[0]
	if text, err = json.Marshal(intended); err != nil || string(text) != `{"what":"shape","want":"fat-tree",`+
		`"is":"cannot-be-told","none":"not-told","needs":"switches.leaf-1.level","cause":null,"passes":false}` {
		t.Errorf("%s, %v", text, err)
	}
}

// FuzzOf reports small networks with switches, hosts and cables of all sorts, some of them down. Whatever is wrong with them each
// line is there, and no figure is above what it can be.
func FuzzOf(f *testing.F) {
	f.Add([]byte{0, 1, 0, 1, 1, 0, 2, 2, 0, 1, 1, 0, 0, 5, 0, 1, 6, 0, 0, 17, 40, 1, 1, 48, 1})
	f.Add([]byte{3, 9, 0, 1, 9, 1, 0, 9, 0, 0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 16, 24, 0, 25, 32, 0})
	f.Add([]byte{6, 3, 1, 1, 3, 0, 2, 3, 0, 1, 0, 2, 0, 4, 8, 0, 5, 9, 1, 40, 17, 0})
	f.Fuzz(func(t *testing.T, in []byte) {
		next := func(n int) int {
			if len(in) == 0 {
				return 0
			}
			b := int(in[0])
			in = in[1:]
			return b % n
		}
		const boxes, ports = 8, 8
		told := Told{Name: "net", Technology: "NDR", Now: next(2) > 0, Want: Want{Rails: next(4), Blocking: big.NewRat(1, 1),
			Shape:      []string{"", cabling.FatTree, RailOnly, cabling.Classic}[next(4)],
			Throughput: big.NewRat(1, 2),
			Tolerance:  cabling.Tolerance{Cables: next(3), Blocking: big.NewRat(2, 1), Throughput: big.NewRat(1, 4)}}}
		for i := range boxes {
			name, group := fmt.Sprint("e", i), strings.Repeat("g", next(3))
			port := func(p int) Port {
				return Port{fmt.Sprint(name, "/", p), "k", []string{"NDR", "FDR"}[next(2)], 1 + next(4)}
			}
			if i > 4 {
				h := Host{Name: name, Key: name, Group: group}
				for p := range ports {
					h.Ports = append(h.Ports, Adapter{port(p), max(NoRail, p+1-next(9)), 1 + next(2)})
				}
				told.Hosts = append(told.Hosts, h)
				continue
			}
			s := Switch{Name: name, Key: name, Group: group, Level: next(4), Down: next(9) == 8}
			for p := range ports {
				s.Ports = append(s.Ports, SwitchPort{port(p), []Joins{Hosts, Switches, Any}[next(3)]})
			}
			told.Switches = append(told.Switches, s)
		}
		used := map[int]bool{}
		for len(in) > 0 {
			a, b, down := next(boxes*ports), next(boxes*ports), []string{"", "", "pulled"}[next(3)]
			if used[a] || used[b] || a == b {
				continue
			}
			used[a], used[b] = true, true
			end := func(n int) string { return fmt.Sprintf("e%d/%d", n/ports, n%ports) }
			told.Cables = append(told.Cables, Link{Cable{end(a), end(b)}, down})
		}
		r := reported(t, told)
		wordsOnly(t, r)
		n := r.Networks[0]
		for _, l := range n.lines() {
			if l[1] == "" || strings.HasPrefix(l[1], " ") {
				t.Errorf("%s: %q", l[0], l[1])
			}
		}
		passes := slices.ContainsFunc(n.Intended, func(i Intended) bool { return i.What == OfThroughput && i.Passes })
		if passes && n.Full == nil {
			t.Error("a throughput passes, and that with all ports in use is not told")
		}
		for _, f := range []*Figures{n.Full, &n.Attached} {
			if f == nil || f.Throughput.High == nil {
				if passes && f != nil && f.Throughput.None != FewPorts {
					t.Errorf("a throughput passes, and there is %+v", f.Throughput)
				}
				continue
			}
			if low := f.Throughput.Low; passes && (low == nil || low.Cmp(big.NewRat(1, 4)) < 0) {
				t.Errorf("a throughput passes that is %+v", f.Throughput)
			}
			if high := f.Throughput.High; high.Sign() < 0 || high.Num().Cmp(high.Denom()) > 0 ||
				f.Throughput.Low != nil && f.Throughput.Low.Cmp(high) > 0 {
				t.Errorf("throughput %+v", f.Throughput)
			}
		}
	})
}
