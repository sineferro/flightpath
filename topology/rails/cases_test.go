// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"fmt"
	"testing"
)

// The base is 2 groups of 4 hosts, h1 to h4 and h5 to h8, with 4 rails on leaves p1l1 to p1l4 and p1l5 to p1l8, one spine on all.
// Each case has the whole answer, and for a yes the worst blocking factor of a leaf and the throughput of the worst piece.
func TestCases(t *testing.T) {
	b := base(2, 4, 4, 1)
	swapped := b.crossed(wire{2, 1, 1}, wire{2, 3, 1})
	short := b.but(nil)
	delete(short, wire{2, 3, 1})
	four := []Label{{1, 1}, {2, 1}, {3, 1}, {4, 1}}
	part := base(2, 2, 2, 1).but(wires{{3, 1, 1}: "p1l1", {4, 1, 1}: "p1l1"})
	unlike := base(1, 2, 4, 2).but(wires{{3, 1, 1}: "p1l3", {3, 2, 1}: "p1l3", {3, 3, 1}: "p1l4", {3, 4, 1}: "p1l4",
		{4, 1, 1}: "p1l3", {4, 2, 1}: "p1l3", {4, 3, 1}: "p1l4", {4, 4, 1}: "p1l4"})
	dual := base(1, 4, 2, 1)
	for k, l := range base(1, 4, 2, 1) {
		dual[wire{k.host, k.rail, 2}] = "p2" + l[2:]
	}
	turned := dual.crossed(wire{2, 1, 1}, wire{2, 1, 2}, wire{2, 2, 1}, wire{2, 2, 2})
	storage := func(s Site, class Class, ports ...Port) Site {
		s.Hosts = append(s.Hosts, Host{Name: "h9", Class: class, Ports: ports})
		return s
	}
	with := func(s Site, change func(*Site)) Site {
		change(&s)
		return s
	}
	halves := map[int]string{1: "a", 2: "a", 3: "b", 4: "b", 5: "c", 6: "c", 7: "d", 8: "d"}
	p := func(rail int, at string) Port { return Port{Label: Label{rail, 1}, Switch: at} }

	for i, c := range []struct {
		name string
		site Site
		now  bool
		want string
	}{
		{"base", b.site(4, 1), false,
			"yes, rail-optimized; pairs 48/48 hosts 8/8; move 0"},
		{"no groups told", b.site(0, 1), false,
			"yes, rail-optimized; pairs 48/48 hosts 8/8; move 0"},
		{"groups that share leaves", with(b.site(4, 1), func(s *Site) { s.regroup(halves) }), false,
			"yes, rail-optimized; pairs 16/16 hosts 8/8; move 0"},
		{"groups that share leaves, two cables crossed", with(swapped.site(4, 1), func(s *Site) {
			s.regroup(halves)
			for l := range 8 {
				s.room(4, fmt.Sprintf("p1l%d", l+1))
			}
		}), false,
			"no, certain; rail-on-several-leaves, a, 1.1, p1l1 p1l3; rail-on-several-leaves, a, 3.1, p1l1 p1l3; " +
				"other-rails-on-leaf, 1.1 3.1, p1l1; other-rails-on-leaf, 1.1 3.1, p1l3; pairs 14/16 hosts 7/8; move 2, h2 " +
				"1.1 p1l3>p1l1, h2 3.1 p1l1>p1l3; cables or labels h2"},
		{"groups that share one leaf", part.site(2, 1), false,
			"yes, rail-optimized; pairs 4/4 hosts 4/4; move 0"},
		{"groups that share one leaf, not told", part.site(0, 1), false,
			"no, as found; rail-on-several-leaves, h1, 2.1, p1l2 p1l4; groups h1; no list: groups-not-told"},
		{"a group over two sets of leaves", with(base(2, 2, 2, 1).site(4, 1), func(s *Site) {
			s.room(2, "p1l1", "p1l2", "p1l3", "p1l4")
		}), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l3; rail-on-several-leaves, g1, 2.1, p1l2 " +
				"p1l4; pairs 4/12 hosts -; no list: no-room"},
		{"two cables crossed", swapped.site(4, 1), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l3; rail-on-several-leaves, g1, 3.1, p1l1 p1l3; " +
				"other-rails-on-leaf, 1.1 3.1, p1l1; other-rails-on-leaf, 1.1 3.1, p1l3; pairs 42/48 hosts 7/8; move 2, h2 " +
				"1.1 p1l3>p1l1, h2 3.1 p1l1>p1l3; cables or labels h2"},
		{"two cables crossed, no numbers", with(swapped.site(4, 1), func(s *Site) { s.blank() }), false,
			"cannot-be-told; numbers h1; numbers h2; numbers h3; numbers h4; " +
				"numbers h5; numbers h6; numbers h7; numbers h8"},
		{"a host one leaf further on", b.but(wires{{2, 1, 1}: "p1l2", {2, 2, 1}: "p1l3", {2, 3, 1}: "p1l4", {2, 4, 1}: "p1l1"}).
			site(4, 1), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l2; rail-on-several-leaves, g1, 2.1, p1l2 p1l3; " +
				"rail-on-several-leaves, g1, 3.1, p1l3 p1l4; rail-on-several-leaves, g1, 4.1, p1l1 p1l4; " +
				"other-rails-on-leaf, 1.1 4.1, p1l1; other-rails-on-leaf, 1.1 2.1, p1l2; other-rails-on-leaf, 2.1 3.1, " +
				"p1l3; other-rails-on-leaf, 3.1 4.1, p1l4; pairs 36/48 hosts 7/8; move 4, h2 1.1 p1l2>p1l1, h2 2.1 " +
				"p1l3>p1l2, h2 3.1 p1l4>p1l3, h2 4.1 p1l1>p1l4; cables or labels h2"},
		{"a host in the wrong group", with(b.site(4, 1), func(s *Site) { s.host(2).Group = "g2" }), false,
			"no, certain; rail-on-several-leaves, g2, 1.1, p1l1 p1l5; rail-on-several-leaves, g2, 2.1, p1l2 " +
				"p1l6; rail-on-several-leaves, g2, 3.1, p1l3 p1l7; rail-on-several-leaves, g2, 4.1, p1l4 p1l8; " +
				"pairs 36/52 hosts 7/8; move 4, h2 1.1 p1l1>p1l5, h2 2.1 p1l2>p1l6, h2 3.1 p1l3>p1l7, h2 4.1 p1l4>p1l8"},
		{"crossed between groups", b.crossed(wire{1, 1, 1}, wire{5, 1, 1}).site(4, 1), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l5; " +
				"rail-on-several-leaves, g2, 1.1, p1l1 p1l5; pairs 42/48 hosts 6/8; " +
				"move 2, h1 1.1 p1l5>p1l1, h5 1.1 p1l1>p1l5"},
		{"crossed between groups, not told", b.crossed(wire{1, 1, 1}, wire{5, 1, 1}).site(0, 1), false,
			"no, as found; rail-on-several-leaves, h1, 1.1, p1l1 p1l5; rail-on-several-leaves, h1, 2.1, p1l2 " +
				"p1l6; rail-on-several-leaves, h1, 3.1, p1l3 p1l7; rail-on-several-leaves, h1, 4.1, p1l4 p1l8; " +
				"groups h1; pairs 42/48 hosts 6/8; move 2, h1 1.1 p1l5>p1l1, h5 1.1 p1l1>p1l5; " +
				"for h1 of 4 h5 of 4"},
		{"an adapter without a cable", with(short.site(4, 1), func(s *Site) { s.host(2).Kind = four }), false,
			"no, certain; no-cable, h2, 3.1; pairs 45/48 hosts 7/8; move 0"},
		{"a smaller kind of host", short.site(4, 1), false,
			"yes, rail-optimized; pairs 45/45 hosts 8/8; move 0"},
		{"kind not told", with(short.site(4, 1), func(s *Site) { s.host(2).Kind = nil }), false,
			"cannot-be-told; host-kind h2"},
		{"a small host on one leaf", func() Site {
			w := base(1, 3, 4, 2)
			delete(w, wire{2, 2, 1})
			delete(w, wire{2, 4, 1})
			return w.site(3, 1)
		}(), false,
			"yes, rail-optimized; pairs 8/8 hosts 3/3; move 0"},
		{"a leaf a host, no numbers", func() Site {
			w := base(1, 4, 4, 1)
			for k := range w {
				w[k] = fmt.Sprintf("p1l%d", k.host)
			}
			return with(w.site(4, 1), func(s *Site) { s.blank() })
		}(), false,
			"no, certain; group-on-different-leaves, g1; all-on-one-leaf, h1, p1l1; " +
				"all-on-one-leaf, h2, p1l2; all-on-one-leaf, h3, p1l3; all-on-one-leaf, h4, p1l4; " +
				"numbers h1; numbers h2; numbers h3; numbers h4"},
		{"one rail", func() Site {
			w := base(2, 4, 4, 1)
			for k := range b {
				if k.rail > 1 {
					delete(w, k)
				}
			}
			return w.site(4, 1)
		}(), false,
			"no, certain; all-on-one-leaf, p1l1; all-on-one-leaf, p1l5; pairs 12/12 hosts -; no list: " +
				"not-aligned"},
		{"storage on two leaves", storage(b.site(4, 1), Other, p(1, "p1l1"), p(2, "p1l2")), false,
			"yes, rail-optimized; pairs 48/48 hosts 8/8; move 0"},
		{"storage, not said", storage(b.site(4, 1), Unsaid, p(0, "p1l1"), p(0, "p1l2")), false,
			"cannot-be-told; has-rails h9; pairs 48/48 hosts 8/8; move 0"},
		{"not said and all the same", storage(b.site(4, 1), Unsaid, p(1, "p1l1"), p(2, "p1l2"), p(3, "p1l3"), p(4, "p1l4")),
			false,
			"cannot-be-told; has-rails h9; pairs 48/48 hosts 8/8; move 0"},
		{"no numbers of one host", with(b.site(4, 1), func(s *Site) { s.blank(2) }), false,
			"cannot-be-told; numbers h2"},
		{"one number not told", with(b.site(4, 1), func(s *Site) { s.host(2).Ports[2].Rail = 0 }), false,
			"cannot-be-told; numbers h2"},
		{"two cables crossed, another host without numbers", with(swapped.site(4, 1), func(s *Site) { s.blank(5) }), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l3; " +
				"rail-on-several-leaves, g1, 3.1, p1l1 p1l3; " +
				"other-rails-on-leaf, 1.1 3.1, p1l1; " +
				"other-rails-on-leaf, 1.1 3.1, p1l3; numbers h5"},
		{"crossed between groups, no numbers", with(base(2, 2, 3, 1).crossed(wire{2, 1, 1}, wire{4, 1, 1}).site(2, 1),
			func(s *Site) { s.blank() }), false,
			"no, certain; group-on-different-leaves, g1; group-on-different-leaves, g2; " +
				"numbers h1; numbers h2; numbers h3; numbers h4"},
		{"rails paired unlike", unlike.site(2, 1), false,
			"yes, rail-optimized; pairs 8/8 hosts 4/4; move 0"},
		{"rails paired unlike, no spines", unlike.site(2, 0), false,
			"no, certain; leaves-not-joined, p1l1 p1l2 p1l3 p1l4; pairs 8/8 hosts 4/4; move 0"},
		{"rails paired unlike, and other pairs asked for", with(unlike.site(2, 1), func(s *Site) {
			s.Intent.Sets = [][]int{{1, 3}, {2, 4}}
		}), false,
			"no, certain; not-asked-for, p1l3; not-asked-for, p1l4; not-asked-for, h3, p1l3 p1l4; not-asked-for, h4, p1l3 " +
				"p1l4; pairs 8/8 hosts -; no list: not-aligned"},
		{"rail sets of unequal size", base(1, 4, 2, 1).but(wires{{1, 3, 1}: "p1l2", {2, 3, 1}: "p1l2", {3, 3, 1}: "p1l2",
			{4, 3, 1}: "p1l2"}).site(4, 1), false,
			"yes, rail-optimized; pairs 18/18 hosts 4/4; move 0"},
		{"two planes", dual.site(4, 1), false,
			"yes, rail-optimized; pairs 24/24 hosts 4/4; move 0"},
		{"both ports of an adapter on one leaf", func() Site {
			w := dual.but(nil)
			for k, l := range w {
				w[k] = "p1" + l[2:]
			}
			return with(w.site(4, 1), func(s *Site) {
				s.room(8, "p1l1", "p1l2", "p1l3", "p1l4")
				s.Links = append(s.Links, Link{A: "p1l3", B: "p1s1"}, Link{A: "p1l4", B: "p1s1"})
			})
		}(), false,
			"no, certain; planes-joined, p1l1; planes-joined, p1l2; pairs 24/24 hosts -; no list: not-aligned"},
		{"the planes of a host swapped", turned.site(4, 1), false,
			"no, certain; planes-joined, p1l1; planes-joined, p1l2; planes-joined, p2l1; planes-joined, p2l2; " +
				"rail-on-several-leaves, g1, 1.1, p1l1 p2l1; rail-on-several-leaves, g1, 1.2, p1l1 p2l1; " +
				"rail-on-several-leaves, g1, 2.1, p1l2 p2l2; rail-on-several-leaves, g1, 2.2, p1l2 p2l2; pairs 12/24 hosts " +
				"3/4; move 4, h2 1.1 p2l1>p1l1, h2 1.2 p1l1>p2l1, h2 2.1 p2l2>p1l2, h2 2.2 p1l2>p2l2; cables or labels h2"},
		{"the planes of a host swapped, no spines", turned.site(4, 0), false,
			"no, certain; planes-joined, p1l1; planes-joined, p1l2; planes-joined, p2l1; planes-joined, p2l2; " +
				"rail-on-several-leaves, g1, 1.1, p1l1 p2l1; rail-on-several-leaves, g1, 1.2, p1l1 p2l1; " +
				"rail-on-several-leaves, g1, 2.1, p1l2 p2l2; rail-on-several-leaves, g1, 2.2, p1l2 p2l2; pairs 12/24 hosts " +
				"3/4; move 4, h2 1.1 p2l1>p1l1, h2 1.2 p1l1>p2l1, h2 2.1 p2l2>p1l2, h2 2.2 p1l2>p2l2; cables or labels h2"},
		{"no planes told", with(dual.site(4, 1), func(s *Site) {
			for h := range s.Hosts {
				for i := range s.Hosts[h].Ports {
					s.Hosts[h].Ports[i].Plane = 0
				}
			}
		}), false,
			"cannot-be-told; planes h1; planes h2; planes h3; planes h4"},
		{"two planes under one spine", with(dual.site(4, 0), func(s *Site) { s.spine("s", "p1l1", "p1l2", "p2l1", "p2l2") }),
			false,
			"no, certain; planes-joined, p1l1 p2l1; pairs 24/24 hosts 4/4; move 0"},
		{"each host a group", base(3, 1, 2, 1).site(1, 1), false,
			"cannot-be-told; no-pair; pairs 0/0 hosts 3/3; move 0"},
		{"each host alone, no groups told", base(3, 1, 2, 1).site(0, 1), false,
			"cannot-be-told; no-pair; pairs 0/0 hosts 3/3; move 0"},
		{"hosts that are compared with nobody", base(5, 1, 2, 1).but(wires{{6, 1, 1}: "p1l1", {6, 2, 1}: "p1l2"}).site(0, 1),
			false,
			"yes, rail-optimized; pairs 2/2 hosts 6/6; move 0; alone h2 h3 h4 h5"},
		{"no spines", base(1, 4, 4, 1).site(4, 0), false,
			"yes, rail-only; pairs 24/24 hosts 4/4; move 0"},
		{"two groups, no spines", b.site(4, 0), false,
			"no, certain; leaves-not-joined, p1l1 p1l2 p1l3 p1l4 p1l5 p1l6 p1l7 p1l8; " +
				"pairs 48/48 hosts 8/8; move 0"},
		{"a spine on two of four leaves", with(base(1, 4, 4, 1).site(4, 0), func(s *Site) { s.spine("s", "p1l1", "p1l2") }),
			false,
			"no, certain; leaves-not-joined, p1l3 p1l4; pairs 24/24 hosts 4/4; move 0"},
		{"a spine a rail", with(base(2, 2, 2, 1).site(2, 0), func(s *Site) {
			s.spine("s1", "p1l1", "p1l3")
			s.spine("s2", "p1l2", "p1l4")
		}), false,
			"yes, rail-only; pairs 4/4 hosts 4/4; move 0"},
		{"a chain of leaves", with(base(1, 4, 3, 1).site(4, 0), func(s *Site) {
			s.spine("s1", "p1l1", "p1l2")
			s.spine("s2", "p1l2", "p1l3")
		}), false,
			"no, certain; leaves-not-joined, p1l1 p1l3; pairs 18/18 hosts 4/4; move 0"},
		{"rail-only asked for", with(b.site(4, 1), func(s *Site) { s.Intent.Kind = Only }), false,
			"no, certain; leaves-not-joined, p1l1 p1l2; pairs 48/48 hosts 8/8; move 0"},
		{"now all spines dead", with(base(1, 4, 4, 1).site(4, 2), func(s *Site) {
			s.at("p1s1").Down, s.at("p1s2").Down = true, true
		}), true,
			"no, certain; leaves-not-joined, p1l1 p1l2 p1l3 p1l4; switch-down, p1s1 p1s2; " +
				"pairs 24/24 hosts 4/4; move 0"},
		{"now one spine dead", with(base(1, 4, 4, 1).site(4, 2), func(s *Site) { s.at("p1s1").Down = true }), true,
			"yes, rail-optimized; pairs 24/24 hosts 4/4; move 0"},
		{"now a leaf dead", with(b.site(4, 1), func(s *Site) { s.at("p1l3").Down = true }), true,
			"no, certain; switch-down, p1l3; pairs 42/48 hosts 4/8; move 0"},
		{"room decides", with(base(1, 4, 2, 1).but(wires{{4, 1, 1}: "p1l3"}).site(4, 1), func(s *Site) {
			s.room(3, "p1l1")
			s.room(4, "p1l2", "p1l3")
			s.Intent.Sets = [][]int{{1}, {2}}
		}), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l3; pairs 9/12 hosts -; no list: no-room"},
		{"four spines", b.site(4, 4), false,
			"yes, rail-optimized; pairs 48/48 hosts 8/8; move 0"},
		{"storage taken for a host with rails", with(b.site(4, 1), func(s *Site) {
			s.Hosts = append(s.Hosts, Host{Name: "h9", Class: Railed, Group: "g1", Kind: four[:1], Ports: []Port{p(1, "p1l2")}})
		}), false,
			"no, certain; rail-on-several-leaves, g1, 1.1, p1l1 p1l2; other-rails-on-leaf, 1.1, p1l2; pairs 48/52 hosts " +
				"8/9; move 1, h9 1.1 p1l2>p1l1"},
		{"four rails on a leaf", func() Site {
			w := wires{}
			for k := range base(1, 4, 8, 1) {
				w[k] = fmt.Sprintf("p1l%d", (k.rail-1)/4+1)
			}
			return w.site(4, 8)
		}(), false,
			"yes, rail-optimized; pairs 48/48 hosts 4/4; move 0"},
	} {
		t.Run(fmt.Sprintf("%d %s", i+1, c.name), func(t *testing.T) {
			of := Cabled
			if c.now {
				of = Now
			}
			got := ask(t, c.site, of)
			if got.text() != c.want {
				t.Errorf("got  %s\nwant %s", got.text(), c.want)
			}
		})
	}
}
