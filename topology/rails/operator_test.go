// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// rows is a site of one line a host: its name, its group or "*", and the leaf of each port by number, "-" for one without a
// cable and "." for one that is not meant. The ports after "|" are of the next plane.
func rows(lines ...string) Site {
	var s Site
	for _, line := range lines {
		f := strings.Fields(line)
		h := Host{Name: f[0], Class: Railed, Group: strings.Trim(f[1], "*")}
		l := Label{0, 1}
		for _, at := range f[2:] {
			if l.Rail++; at == "|" {
				l = Label{0, l.Plane + 1}
				continue
			}
			if at != "." {
				h.Kind = append(h.Kind, l)
			}
			if at != "." && at != "-" {
				h.Ports = append(h.Ports, Port{Label: l, Switch: at})
				s.at(at)
			}
		}
		s.Hosts = append(s.Hosts, h)
	}
	return s
}

// under adds a spine to the leaves that are named by one letter each.
func (s Site) under(spine, leaves string) Site {
	s.spine(spine, strings.Split(leaves, "")...)
	return s
}

func (s Site) dead(names ...string) Site {
	for _, n := range names {
		s.at(n).Down = true
	}
	return s
}

func (s Site) but(change func(*Site)) Site {
	change(&s)
	return s
}

// What an operator meets, and what the answer has to lead to.
func TestOperator(t *testing.T) {
	pod := []string{"1 a A B C D", "2 a A B C D", "3 a A B C D", "4 a A B C D",
		"5 b E F G H", "6 b E F G H", "7 b E F G H", "8 b E F G H"}
	with := func(n int, line string) []string {
		out := slices.Clone(pod)
		out[n-1] = line
		return out
	}
	const all = "ABCDEFGH"
	crossed := with(2, "2 a C B A D")
	const cross = "; rail-on-several-leaves, a, 1.1, A C; rail-on-several-leaves, a, 3.1, A C" +
		"; other-rails-on-leaf, 1.1 3.1, A" +
		"; other-rails-on-leaf, 1.1 3.1, C"
	dual := []string{"1 a A B | C D", "2 a A B | C D", "3 a A B | C D", "4 a A B | C D"}
	unsaid := Host{Name: "9", Ports: []Port{{Switch: "A"}}}
	for _, c := range []struct {
		name string
		site Site
		now  bool
		want string
	}{
		{"one wrong cable between two pairs, no groups told",
			rows("1 * A B C D", "2 * A B C H", "3 * E F G H", "4 * E F G H").under("S", all), false,
			"no, as found; rail-on-several-leaves, 1, 1.1, A E; rail-on-several-leaves, 1, 2.1, B F" +
				"; rail-on-several-leaves, 1, 3.1, C G; rail-on-several-leaves, 1, 4.1, D H" +
				"; groups 1; no list: groups-not-told"},
		{"two hosts that are not alike, no groups told", rows("1 * A B C D", "2 * A B C E").under("S", "ABCDE"), false,
			"no, as found; rail-on-several-leaves, 1, 4.1, D E; groups 1; no list: groups-not-told"},
		{"a pod in disorder beside another", rows("1 * B A C", "2 * A C B", "3 * A B C", "4 * E F G", "5 * E F G").
			under("S", "ABCEFG"), false,
			"no, certain; rail-on-several-leaves, 1, 1.1, A B; rail-on-several-leaves, 1, 2.1, A B C" +
				"; rail-on-several-leaves, 1, 3.1, B C; all-on-one-leaf, B" +
				"; other-rails-on-leaf, 1.1 2.1, A" +
				"; other-rails-on-leaf, 1.1 2.1 3.1, B" +
				"; other-rails-on-leaf, 2.1 3.1, C" +
				"; groups 1; no list: groups-not-told"},
		{"a cable missing, no groups told", rows("1 * A B C D", "2 * A B C -", "3 * E F G H", "4 * E F G H").under("S", all),
			false, "no, certain; no-cable, 2, 4.1; pairs 7/8 hosts 3/4; move 0"},
		{"two kinds in a pod, no groups told", rows("1 * A B C D", "2 * A B C D", "3 * A . C .", "4 * A . C .",
			"5 * E F G H", "6 * E F G -", "7 * E F G H").under("S", all), false,
			"no, certain; no-cable, 6, 4.1; pairs 24/26 hosts 6/7; move 0"},
		{"racks that share a leaf, no groups told", rows("1 * A B", "2 * A B", "3 * A C", "4 * A C").under("S", "ABC"), false,
			"no, as found; rail-on-several-leaves, 1, 2.1, B C; groups 1; no list: groups-not-told"},

		{"both ports of an adapter on a leaf, and leaves to spare", rows("1 a A B | A B", "2 a A B | A B").but(func(s *Site) {
			s.at("C")
			s.at("D")
		}).under("S", "ABCD"), false,
			"no, certain; planes-joined, A; planes-joined, B; pairs 4/4 hosts -; no list: not-aligned"},
		{"a free leaf only of the other plane", rows("1 a A A | C D", "2 b B . | C .").but(func(s *Site) { s.at("E") }).
			under("P", "AB").under("Q", "CDE"), false,
			"no, certain; all-on-one-leaf, A; pairs 0/0 hosts -; no list: " + string(Alone)},

		{"leaves of its own wanted", rows("1 a A B", "2 a A B", "3 b A B", "4 b A B").under("S", "AB").
			but(func(s *Site) { s.Intent.OwnLeaves = true }), false,
			"no, certain; leaf-of-several-groups, A; leaf-of-several-groups, B; pairs 4/4 hosts -; no " +
				"list: not-aligned"},

		{"spines dead, a cable missing before", rows(with(2, "2 a A B - D")...).under("S", all).dead("S"), true,
			"no, certain; no-cable, 2, 3.1; leaves-not-joined, A B C D E F G H; switch-down, S; pairs 45/48 hosts 7/8; " +
				"move 0"},
		{"spines dead, two cables crossed before", rows(crossed...).under("S", all).dead("S"), true,
			"no, certain" + cross + "; leaves-not-joined, A B C D E F G H; switch-down, S" +
				"; pairs 42/48 hosts 7/8; move 2, 2 1.1 C>A, 2 3.1 A>C; cables or labels 2"},
		{"a leaf not cabled up, and two cables crossed", rows(crossed...).under("S", "ABCDEFG"), false,
			"no, certain" + cross + "; leaves-not-joined, H; pairs 42/48 hosts 7/8" +
				"; move 2, 2 1.1 C>A, 2 3.1 A>C; cables or labels 2"},
		{"a host that is not classified", rows(pod[:4]...).under("S", "ABCD").
			but(func(s *Site) { s.Hosts = append(s.Hosts, unsaid) }), false,
			"cannot-be-told; has-rails 9; pairs 24/24 hosts 4/4; move 0"},
		{"the same, spines dead", rows(pod[:4]...).under("S", "ABCD").dead("S").
			but(func(s *Site) { s.Hosts = append(s.Hosts, unsaid) }), true,
			"no, certain; leaves-not-joined, A B C D; switch-down, S; pairs 24/24 hosts " +
				"4/4; move 0"},

		{"a number twice in a host", rows(pod...).under("S", all).but(func(s *Site) { s.Hosts[1].Ports[2].Rail = 1 }), false,
			"no, certain; impossible-numbers, 2, 1.1; pairs 36/36 hosts 7/8; move 0"},
		{"a number twice, and no kind told", rows(pod...).under("S", all).
			but(func(s *Site) { s.Hosts[1].Ports[2].Rail, s.Hosts[1].Kind = 1, nil }), false,
			"no, certain; impossible-numbers, 2, 1.1; pairs 36/36 hosts 7/8; move 0"},
		{"a number that is not meant", rows(pod...).under("S", all).but(func(s *Site) { s.Hosts[1].Ports[2].Rail = 5 }), false,
			"no, certain; impossible-numbers, 2, 5.1; pairs 36/36 hosts 7/8; move 0"},
		{"a dead leaf", rows(pod...).under("S", all).dead("C"), true,
			"no, certain; switch-down, C; pairs 42/48 hosts 4/8; move 0"},
		{"a cable from a leaf to a spine of the other plane", rows(dual...).under("P", "AB").under("Q", "CDB"), false,
			"no, certain; planes-joined, B-Q; pairs 24/24 hosts 4/4; move 0"},
		{"a new pod not cabled up", rows(pod...).under("S", "ABCD"), false,
			"no, certain; leaves-not-joined, E F G H; pairs 48/48 hosts 8/8; move 0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			of := Cabled
			if c.now {
				of = Now
			}
			if got := ask(t, c.site, of).text(); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// What is less clear, with little between one answer and another.
func TestCloseCalls(t *testing.T) {
	const none = "no list: not-aligned"
	own := func(s *Site) { s.Intent.OwnLeaves = true }
	pairs := func(lines ...string) Site {
		s := rows(append(lines, "h * E F G H", "i * E F G H")...)
		s.at("X")
		s.at("Y")
		return s.under("S", "ABCDEFGHXY")
	}
	for _, c := range []struct {
		name string
		site Site
		now  bool
		want string
	}{
		{"a rail beyond those told, in no plane", rows("1 a A B | C D", "2 a A B | C D").under("P", "AB").under("Q", "CD").
			but(func(s *Site) { s.Rails, s.Hosts[1].Kind, s.Hosts[1].Ports[0].Label = 2, nil, Label{3, 0} }), false,
			"no, certain; impossible-numbers, 2, 3.0; pairs 0/0 hosts 1/2; move 0"},
		{"no numbers, and a port more than is meant", rows("1 a A B C", "2 a A B .").under("S", "ABC").but(func(s *Site) {
			s.Hosts[1].Ports = append(s.Hosts[1].Ports, Port{Switch: "C"})
			s.blank(2)
		}), false,
			"no, certain; impossible-numbers, 2; pairs 0/0 hosts 1/2; move 0"},
		{"no list, and the spine of a rail-optimized fabric dead", rows("1 a A B C", "2 a A B C", "3 b B D E", "4 b B D E").
			under("S", "ABCDE").dead("S"), true,
			"no, certain; other-rails-on-leaf, 1.1 2.1, B; leaves-not-joined, A B C D E; switch-down, S; pairs 6/6 hosts " +
				"-; " + none},
		{"no list, and the leaves never joined", rows("1 a A B C", "2 a A B C", "3 b B D E", "4 b B D E"), true,
			"no, certain; other-rails-on-leaf, 1.1 2.1, B; pairs 6/6 hosts -; " + none},
		{"the same as cabled", rows("1 a A B C", "2 a A B C", "3 b B D E", "4 b B D E"), false,
			"no, certain; other-rails-on-leaf, 1.1 2.1, B; pairs 6/6 hosts -; " + none},
		{"a leaf with as many ports of two planes", rows("1 a A B | A C").under("S", "AB").under("T", "C"), false,
			"no, certain; planes-joined, A; pairs 0/0 hosts -; no list: " + string(Alone)},
		{"a host left out that might share a rail", rows("1 a A B C", "2 a A B C", "3 b A B C").under("S", "AB").
			but(func(s *Site) { s.Hosts[2].Ports[1].Rail = 1 }), false,
			"no, certain; impossible-numbers, 3, 1.1; pairs 3/3 hosts 2/3; move 0"},
		{"the only port of a rail that two leaves share is down", rows("1 a A A B", "2 b C D C").
			under("S", "AC").under("T", "AD").under("U", "BC").but(func(s *Site) { s.Hosts[0].Ports[0].Down = true }), true,
			"no, certain; no-cable, 1, 1.1; pairs 0/0 hosts 1/2; move 0"},
		{"a leaf for a group that was found and another", rows("1 a A B", "2 * A B").under("S", "AB").but(own), false,
			"no, as found; leaf-of-several-groups, 2, A; leaf-of-several-groups, 2, B; groups 2; no " +
				"list: groups-not-told"},
		{"racks that share a leaf and are not to", rows("1 * A B", "2 * A B", "3 * A C", "4 * A C").under("S", "ABC").
			but(own), false,
			"no, certain; rail-on-several-leaves, 1, 2.1, B C; groups 1; no list: groups-not-told"},
		{"a host beside two groups with leaves of their own", rows("1 a A B", "2 b C D", "3 * A D").under("S", "ABCD").
			but(own), false,
			"no, certain; leaf-of-several-groups, 3, A; leaf-of-several-groups, 3, D; groups 3; no " +
				"list: groups-not-told"},
		{"a host that is in no way of the group beside it", rows("1 a A B", "2 a A B", "3 * A C").under("S", "ABC").
			but(own), false,
			"no, certain; leaf-of-several-groups, 3, A; groups 3; no list: groups-not-told"},
		{"a leaf for two groups and one that was found", rows("1 a A B", "2 b A B", "3 * A B").under("S", "AB").but(own), false,
			"no, certain; leaf-of-several-groups, A; leaf-of-several-groups, B; pairs 0/0 hosts -; no list: " +
				string(Alone)},
		{"one of two hosts on another leaf, which has no room", rows("1 a A B C", "2 a D B C").under("S", "ABCD").
			but(func(s *Site) { s.room(1, "A"); s.room(2, "D") }), false,
			"no, certain; rail-on-several-leaves, a, 1.1, A D; pairs 2/3 hosts 1/2; move 1, 1 1.1 A>D"},
		{"planes joined by a cable and by a spine of no plane", rows("1 a A B | C D", "2 a A B | C D").under("P", "AB").
			under("Q", "CDB").under("R", "AC"), false,
			"no, certain; planes-joined, A C; pairs 4/4 hosts 2/2; move 0"},
		{"planes joined at a spine that has most cables of leaves without ports", rows("1 a A B | C D", "2 a A B | C D").
			but(func(s *Site) { s.at("X"); s.at("Y"); s.at("Z") }).under("P", "AB").under("Q", "BCDXYZ"), false,
			"no, certain; planes-joined, B-Q; pairs 4/4 hosts 2/2; move 0"},
		{"most of a smaller kind", pairs("1 * A B C D", "2 * A B C D", "3 * A . C .", "4 * A . C .", "5 * A . C .",
			"6 * E F G D"), false,
			"no, as found; rail-on-several-leaves, 1, 1.1, A E; rail-on-several-leaves, 1, 2.1, B F; " +
				"rail-on-several-leaves, 1, 3.1, C G; rail-on-several-leaves, 1, 4.1, D H; groups 1; pairs 32/34 hosts " +
				"7/8; move 1, 6 4.1 D>H; for 1 of 5 6 of 3"},
		{"two unlike three, and one more", pairs("1 * A B C D", "2 * A B C D", "3 * A B C D", "4 * A B C X", "5 * A B C X",
			"6 * A B Y D"), false,
			"no, as found; rail-on-several-leaves, 1, 3.1, C Y; rail-on-several-leaves, 1, 4.1, D X; " +
				"groups 1; pairs 29/32 hosts 7/8; move 1, 6 3.1 Y>C; for 1 of 4 4 of 2"},
		{"a host between two groups", pairs("1 * A B C D", "2 * A B C D", "3 * A B C H", "4 * A B G H"), false,
			"no, as found; rail-on-several-leaves, 1, 1.1, A E; rail-on-several-leaves, 1, 2.1, B F; " +
				"rail-on-several-leaves, 1, 3.1, C G; rail-on-several-leaves, 1, 4.1, D H; groups 1; no list: " +
				"groups-not-told"},
		{"a leaf full with a host whose numbers are wrong", rows("1 a A B", "2 a A B", "3 a C B", "4 a A D").under("S", "ABCD").
			but(func(s *Site) { s.Hosts[3].Ports[1].Rail = 1; s.room(3, "A") }), false,
			"no, certain; impossible-numbers, 4, 1.1; rail-on-several-leaves, a, 1.1, A C; pairs " +
				"4/6 hosts -; no list: no-room"},
		{"two as many, and another group beside", rows("1 a B A", "2 a A B", "3 b A B", "4 b A B").under("S", "AB"), false,
			"no, certain; rail-on-several-leaves, a, 1.1, A B; rail-on-several-leaves, a, 2.1, A B; all-on-one-leaf, A; " +
				"all-on-one-leaf, B; other-rails-on-leaf, 1.1 2.1, A; other-rails-on-leaf, 1.1 2.1, B; pairs 2/4 hosts " +
				"3/4; move 2, 1 1.1 B>A, 1 2.1 A>B; cables or labels 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			of := Cabled
			if c.now {
				of = Now
			}
			if got := ask(t, c.site, of).text(); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestMostRails(t *testing.T) {
	for _, n := range []int{MaxRails - 1, MaxRails} {
		row := func(name string) string {
			var at strings.Builder
			for i := range n {
				_, _ = fmt.Fprint(&at, " ", name, i)
			}
			return at.String()
		}
		if a := ask(t, rows("1 a"+strings.Repeat(" A", n), "2 a"+strings.Repeat(" A", n)), Cabled); a.Word != No {
			t.Errorf("%d rails on one leaf: %s", n, a.text())
		}
		s := rows("1 a"+row("L"), "2 a"+row("L"), "3 b"+row("M"), "4 b"+row("M"))
		for i := range n {
			s.spine(fmt.Sprint("S", i), fmt.Sprint("L", i), fmt.Sprint("M", i))
		}
		if a := ask(t, s, Cabled); a.Word != Yes || a.Kind != Only || len(a.Sets) != n {
			t.Errorf("%d rails, a spine for each: %s", n, a.text())
		}
	}
}

// Twice the hosts, half of them not classified, are twice the work.
func TestWorkGrows(t *testing.T) {
	work := func(hosts int) int64 {
		s := base(hosts/8, 8, 8, 1).site(8, 1)
		for i := range hosts / 2 {
			s.Hosts[2*i].Class = Unsaid
		}
		p := s.Hosts[0].Ports
		p[0].Switch, p[1].Switch = p[1].Switch, p[0].Switch
		v, err := read(s, false)
		if err == nil {
			_, err = v.answer(nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		return v.work
	}
	if one, two := work(64), work(128); two > 3*one {
		t.Errorf("%d and then %d", one, two)
	}
}

// Host 2 has number 5 where others have 3.
func TestNumberOfNoOther(t *testing.T) {
	s := rows("1 a A B C D", "2 a A B . D C", "3 a A B C D").under("S", "ABCD")
	if a := ask(t, s, Cabled); a.Word != Yes || len(a.Labels) != 1 {
		t.Errorf("%s, %v", a.text(), a.Labels)
	}
	for name, s := range map[string]Site{
		"rails told":        s.but(func(s *Site) { s.Rails = 5 }),
		"one host has more": rows("1 a A B C D .", "2 a A B C D E", "3 a A B C D .").under("S", "ABCDE"),
	} {
		if a := ask(t, s, Cabled); a.Word != Yes || len(a.Labels) != 0 {
			t.Errorf("%s: %s, %v", name, a.text(), a.Labels)
		}
	}
}

// A look at two leaves is as much work as there are words in what they reach.
func TestWorkOfLeaves(t *testing.T) {
	const leaves, spines = 40, 64 * 20
	var s Site
	for l := range leaves {
		name := fmt.Sprint("L", l)
		s.at(name)
		s.Hosts = append(s.Hosts, Host{Name: name, Class: Railed, Ports: []Port{{Label: Label{1, 1}, Switch: name}}})
	}
	for j := range spines {
		s.spine(fmt.Sprint("S", j), fmt.Sprint("L", j%leaves))
	}
	v, err := read(s, false)
	if err != nil {
		t.Fatal(err)
	}
	up, err := v.ways()
	if err != nil {
		t.Fatal(err)
	}
	before := v.work
	if r, err := v.scan(v.hosts, up); err != nil || !r.sharing || v.work-before < leaves*leaves/2*spines/64 {
		t.Errorf("%d for %d leaves and %d spines, %v", v.work-before, leaves, spines, err)
	}
}
