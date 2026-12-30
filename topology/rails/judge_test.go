// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestInput(t *testing.T) {
	for name, change := range map[string]func(*Site){
		"a switch twice":              func(s *Site) { s.Switches = append(s.Switches, Switch{Name: "p1l1", Level: 1}) },
		"a switch without a level":    func(s *Site) { s.at("p1l1").Level = 0 },
		"a host twice":                func(s *Site) { s.host(1).Name = "h2" },
		"a class that is none":        func(s *Site) { s.host(1).Class = 3 },
		"a cable to nowhere":          func(s *Site) { s.Links[0].A = "x" },
		"a cable to itself":           func(s *Site) { s.Links[0].A = s.Links[0].B },
		"a port at no switch":         func(s *Site) { s.host(1).Ports[0].Switch = "x" },
		"a number that cannot be":     func(s *Site) { s.host(1).Ports[0].Rail = MaxRails + 1 },
		"too many rails":              func(s *Site) { s.Rails = MaxRails + 1 },
		"a kind with a number twice":  func(s *Site) { s.host(1).Kind[0].Rail = 2 },
		"a kind without a plane":      func(s *Site) { s.host(1).Kind[0].Plane = 0 },
		"an intent for other rails":   func(s *Site) { s.Rails, s.Intent.Sets = 4, [][]int{{1, 2}, {3}} },
		"an intent with a rail twice": func(s *Site) { s.Intent.Sets = [][]int{{1, 2}, {3, 4, 1}} },
	} {
		s := base(2, 4, 4, 1).site(4, 1)
		change(&s)
		if a, err := Cabled(s); !errors.Is(err, ErrInput) {
			t.Errorf("%s: %s, %v", name, a.text(), err)
		}
	}
	if _, err := Cabled(Site{Hosts: make([]Host, MaxHosts+1)}); !errors.Is(err, ErrSize) {
		t.Errorf("too many hosts: %v", err)
	}
	if a, err := Cabled(Site{}); err != nil || a.Word != Open {
		t.Errorf("nothing at all: %s, %v", a.text(), err)
	}
}

// Nothing told but the cables: the ports of a host say how many rails there are.
func TestOnlyCables(t *testing.T) {
	bare := func(w wires) Site {
		s := w.site(0, 1)
		s.blank()
		for i := range s.Hosts {
			s.Hosts[i].Kind = nil
		}
		return s
	}
	apart := base(1, 2, 3, 1)
	for k := range apart {
		if k.host == 2 && k.rail == 3 {
			apart[k] = "p1l1"
		}
	}
	for _, c := range []struct {
		site Site
		want string
	}{
		{bare(base(1, 2, 3, 1)), "cannot-be-told; numbers h1; numbers h2"},
		{bare(apart), "no, as found; group-on-different-leaves, h1; numbers h1; " +
			"groups h1; numbers h2"},
	} {
		if got := ask(t, c.site, Cabled).text(); got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
	// Each leaf has one port of each host, and two numbers are told for it.
	s := base(1, 2, 3, 1).site(3, 1)
	s.blank()
	s.host(1).Ports[0].Rail, s.host(2).Ports[0].Rail = 1, 2
	if got := ask(t, s, Cabled); got.Word != No || got.Faults[0].Rule != Unlike {
		t.Errorf("%s", got.text())
	}
}

// With data missing, or with groups that are only found, some faults are certain all the same.
func TestNoAllTheSame(t *testing.T) {
	not := func(rule Rule, s Site) {
		t.Helper()
		a := ask(t, s, Cabled)
		is := func(f Fault) bool { return f.Rule == rule && !f.Found }
		if a.Word != No || !a.Certain || !slices.ContainsFunc(a.Faults, is) {
			t.Errorf("want %s, got %s", rule, a.text())
		}
	}
	b := base(2, 4, 4, 1)
	not(NotJoined, b.crossed(wire{1, 1, 1}, wire{5, 1, 1}).site(0, 0))
	s := b.site(4, 0)
	s.host(8).Class = Unsaid
	not(NotJoined, s)
	s = base(1, 4, 4, 1).site(4, 0)
	s.blank(2)
	s.Intent.Kind = Optimized
	not(NotJoined, s)
	s = b.site(4, 0)
	s.host(2).Ports[2].Rail = 1
	not(NotJoined, s)
	s = base(1, 2, 4, 1).site(2, 1) // four ports in one piece, and two rails
	s.Rails, s.Planes = 2, 2
	s.blank()
	for i := range s.Hosts {
		h := &s.Hosts[i]
		h.Kind = nil
		for p := range h.Ports {
			h.Ports[p].Plane = 0
		}
	}
	not(Planes, s)
}

// The leaf that has no way is named, and not the seven others.
func TestLonely(t *testing.T) {
	s := base(2, 4, 4, 1).site(4, 1)
	s.Links = slices.DeleteFunc(s.Links, func(l Link) bool { return l.A == "p1l8" })
	if a := ask(t, s, Cabled); len(a.Faults) != 1 || !slices.Equal(a.Faults[0].Switches, []string{"p1l8"}) {
		t.Errorf("%s", a.text())
	}
	for i := range s.Hosts {
		s.Hosts[i].Ports = nil
	}
	if a := ask(t, s, Cabled); a.Word != No || len(a.Faults) != 8 || a.List.None != "" || len(a.List.Moves) != 0 {
		t.Errorf("no cable at all: %s", a.text())
	}
}

// Leaves joined as neither kind are no reason to move a cable: h3 has fewer rails than h1, on the same leaves.
func TestNothingToMove(t *testing.T) {
	w := wires{{1, 1, 1}: "p1l5", {1, 2, 1}: "p1l5", {1, 3, 1}: "p1l6", {1, 4, 1}: "p1l6",
		{2, 1, 1}: "p1l1", {2, 2, 1}: "p1l2", {2, 3, 1}: "p1l3", {2, 4, 1}: "p1l4",
		{3, 1, 1}: "p1l5", {3, 2, 1}: "p1l5", {3, 3, 1}: "p1l6"}
	s := w.site(0, 0)
	for i, g := range []string{"a", "b", "c"} {
		s.Hosts[i].Group = g
	}
	if a := ask(t, s, Cabled); a.Word != No || a.List.None != "" || len(a.List.Moves) != 0 {
		t.Errorf("%s", a.text())
	}
}

// Ports for others leave less room.
func TestRoom(t *testing.T) {
	s := base(1, 4, 2, 1).but(wires{{4, 1, 1}: "p1l3"}).site(4, 1)
	s.room(4, "p1l1", "p1l2", "p1l3")
	if a := ask(t, s, Cabled); len(a.List.Moves) != 1 {
		t.Errorf("%s", a.text())
	}
	s.Hosts = append(s.Hosts, Host{Name: "o", Class: Other, Ports: []Port{{Switch: "p1l1"}}})
	if a := ask(t, s, Cabled); a.List.None != NoRoom || a.List.Moves != nil {
		t.Errorf("a storage host on the leaf: %s", a.text())
	}
}

func TestNow(t *testing.T) {
	// Groups that were found stay found: a no that rests on them is not certain because something else is asked.
	s := base(2, 4, 4, 1).crossed(wire{1, 1, 1}, wire{5, 1, 1}).site(0, 2)
	s.at("p1s1").Down = true
	was, now := ask(t, s, Cabled), ask(t, s, Now)
	if was.text() != now.text() || now.Certain {
		t.Errorf("cabled %s\nnow    %s", was.text(), now.text())
	}
	s.host(1).Ports[0].Down, s.host(5).Ports[0].Down = true, true
	if now = ask(t, s, Now); len(now.Groups) != 1 || now.Groups[0] != was.Groups[0] {
		t.Errorf("now %+v, cabled %+v", now.Groups, was.Groups)
	}
	// A dead leaf neither parts a group nor takes a port that was never seen for one that is not meant.
	s = base(1, 4, 2, 1).site(0, 1)
	s.host(2).Kind = nil
	s.at("p1l1").Down = true
	if got, want := ask(t, s, Now).text(), "no, certain; switch-down, p1l1; pairs 6/12 hosts 0/4; move 0"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// One cable of a host, and one of a leaf.
	s = base(1, 4, 2, 1).site(4, 1)
	s.host(3).Ports[1].Down = true
	s.Links[0].Down = true
	if got, want := ask(t, s, Now).text(), "no, certain; no-cable, h3, 2.1; "+
		"leaves-not-joined, p1l1 p1l2; pairs 9/12 hosts 3/4; move 0"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := ask(t, s, Cabled); got.Word != Yes {
		t.Errorf("as cabled: %s", got.text())
	}
	s.host(3).Ports[1].Down = false
	if got, want := ask(t, s, Now).text(), "no, certain; leaves-not-joined, p1l1 p1l2; "+
		"pairs 12/12 hosts 4/4; move 0"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// A host of which nobody says whether it has rails still counts for the groups when a leaf is dead.
	s = base(1, 4, 2, 1).but(wires{{5, 1, 1}: "p1l1", {5, 2, 1}: "p1l9"}).site(0, 1)
	s.host(5).Class = Unsaid
	if got := ask(t, s, Now); got.Word != Open {
		t.Errorf("%s", got.text())
	}
}

// Order changes nothing, and neither do names, but for which of several least lists there is.
func TestRelations(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(5, 6))
	words := map[Word]int{}
	for range 1500 {
		s := smallSite(r)
		a := ask(t, s, Cabled)
		words[a.Word]++
		mixed := s
		mixed.Hosts, mixed.Switches, mixed.Links = slices.Clone(s.Hosts), slices.Clone(s.Switches), slices.Clone(s.Links)
		for i := range mixed.Hosts {
			h := &mixed.Hosts[i]
			h.Ports, h.Kind = slices.Clone(h.Ports), slices.Clone(h.Kind)
			r.Shuffle(len(h.Ports), func(i, j int) { h.Ports[i], h.Ports[j] = h.Ports[j], h.Ports[i] })
			r.Shuffle(len(h.Kind), func(i, j int) { h.Kind[i], h.Kind[j] = h.Kind[j], h.Kind[i] })
		}
		r.Shuffle(len(mixed.Hosts), func(i, j int) { mixed.Hosts[i], mixed.Hosts[j] = mixed.Hosts[j], mixed.Hosts[i] })
		r.Shuffle(len(mixed.Switches), func(i, j int) {
			mixed.Switches[i], mixed.Switches[j] = mixed.Switches[j], mixed.Switches[i]
		})
		r.Shuffle(len(mixed.Links), func(i, j int) { mixed.Links[i], mixed.Links[j] = mixed.Links[j], mixed.Links[i] })
		for i := range mixed.Links {
			if l := &mixed.Links[i]; r.IntN(2) == 0 {
				l.A, l.B = l.B, l.A
			}
		}
		// Leaves joined as neither kind are no reason to move a host.
		if a.Word == No && !slices.ContainsFunc(a.Faults, func(f Fault) bool { return f.Rule != NotJoined }) &&
			a.List != nil && len(a.List.Moves) > 0 {
			t.Fatalf("%s", a.text())
		}
		if b := ask(t, mixed, Cabled); a.text() != b.text() {
			t.Fatalf("in another order\n%s\n%s", a.text(), b.text())
		}
		// Names in the other direction.
		turn := func(name string) string {
			if name == "" {
				return ""
			}
			return fmt.Sprintf("%c%s", 'z'-name[0]+'a', strings.Map(func(c rune) rune { return 'z' - c + 'a' }, name))
		}
		for i := range mixed.Switches {
			mixed.Switches[i].Name = turn(mixed.Switches[i].Name)
		}
		for i := range mixed.Links {
			mixed.Links[i].A, mixed.Links[i].B = turn(mixed.Links[i].A), turn(mixed.Links[i].B)
		}
		for i := range mixed.Hosts {
			h := &mixed.Hosts[i]
			h.Name, h.Group = turn(h.Name), turn(h.Group)
			for p := range h.Ports {
				h.Ports[p].Switch = turn(h.Ports[p].Switch)
			}
		}
		b := ask(t, mixed, Cabled)
		rules := func(a Answer) []string {
			out := []string{string(a.Word), string(a.Kind), fmt.Sprint(a.Certain, len(a.Missing), len(a.Alone), a.Sets)}
			if a.Pairs != nil {
				out = append(out, fmt.Sprint("pairs", *a.Pairs))
			}
			if a.List != nil {
				out = append(out, fmt.Sprint("list", len(a.List.Moves), a.List.None))
			}
			for _, f := range a.Faults {
				out = append(out, string(f.Rule))
			}
			slices.Sort(out)
			return out
		}
		// Of two hosts that differ the first is taken to be right, and the list can hang on that, and fault 7 on it.
		if a.List != nil && (len(a.List.Moves) > 0 || len(b.List.Moves) > 0) {
			a.List, b.List = nil, nil
			joined := func(f Fault) bool { return f.Rule == NotJoined }
			a.Faults, b.Faults = slices.DeleteFunc(a.Faults, joined), slices.DeleteFunc(b.Faults, joined)
		}
		if x, y := rules(a), rules(b); !slices.Equal(x, y) {
			t.Fatalf("with other names\n%v\n%v", x, y)
		}
	}
	if words[Yes] < 100 || words[No] < 100 || words[Open] < 100 {
		t.Errorf("too much alike: %v", words)
	}
}

// 18 units of 72 hosts with 8 adapters, with cables crossed within groups and between them.
func TestLarge(t *testing.T) {
	w := Want{Radix: 144, Rails: 8, Hosts: 1296, Blocking: one, OnLeaf: 1, Group: 72}
	p, err := Two(w)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := p.cabled(w)
	start := time.Now()
	pairs := 18 * 8 * 72 * 71 / 2
	if a := ask(t, s, Cabled); a.Word != Yes || *a.Pairs != (Share{pairs, pairs}) || a.Hosts.Good != 1296 {
		t.Errorf("%s", a.text())
	}
	t.Logf("right: %v", time.Since(start))
	r := rand.New(rand.NewPCG(7, 8))
	moved := map[[2]int]bool{}
	for range 100 {
		x, y, i := r.IntN(1296), r.IntN(1296), r.IntN(8)
		j := (i + 1) % 8
		if a, b := [2]int{x, i}, [2]int{y, j}; !moved[a] && !moved[b] {
			one, two := &s.Hosts[x].Ports[i].Switch, &s.Hosts[y].Ports[j].Switch
			*one, *two = *two, *one
			moved[a], moved[b] = true, true
		}
	}
	for _, told := range []bool{true, false} {
		for i := range s.Hosts {
			if s.Hosts[i].Group = ""; told {
				s.Hosts[i].Group = fmt.Sprint("g", i/72)
			}
		}
		start = time.Now()
		a := ask(t, s, Cabled)
		t.Logf("%d cables crossed, groups told %v: %v", len(moved), told, time.Since(start))
		if a.Word != No || !a.Certain || len(a.List.Moves) != len(moved) {
			t.Errorf("%s, %v, %d moves, %s", a.Word, a.Certain, len(a.List.Moves), a.List.None)
		}
	}
}

// A fabric whose switches all differ is refused before the work is done.
func TestWork(t *testing.T) {
	var s Site
	for i := range 40000 {
		s.Switches = append(s.Switches, Switch{Name: fmt.Sprint("a", i), Level: 1}, Switch{Name: fmt.Sprint("b", i), Level: 2})
		s.Links = append(s.Links, Link{A: fmt.Sprint("a", i), B: fmt.Sprint("b", i)})
	}
	s.Switches = s.Switches[:MaxSwitches]
	s.Links = s.Links[:MaxSwitches/2]
	start := time.Now()
	if _, err := Cabled(s); !errors.Is(err, ErrSize) {
		t.Errorf("%v after %v", err, time.Since(start))
	}
}

func FuzzCabled(f *testing.F) {
	f.Add([]byte{2, 4, 0, 1, 2, 1, 1, 2, 1, 3, 4, 1, 1, 1, 0, 2, 0, 1, 2, 0, 1, 3, 2, 3})
	f.Add([]byte{1, 2, 7, 0, 0, 0, 1, 1, 0, 2, 2, 0, 0, 1, 9, 9, 9, 200, 3, 1, 1})
	f.Fuzz(func(t *testing.T, in []byte) {
		next := func(n int) int {
			if len(in) == 0 {
				return 0
			}
			b := int(in[0])
			in = in[1:]
			return b % n
		}
		var s Site
		switches := 1 + next(8)
		for i := range switches {
			s.Switches = append(s.Switches, Switch{fmt.Sprint(i), 1 + next(3), next(4) * 3, next(9) == 8})
		}
		s.Rails, s.Planes = next(6), next(3)
		s.Intent.Kind, s.Intent.OwnLeaves = []Kind{"", Optimized, Only}[next(3)], next(2) == 1
		for i := range next(9) {
			h := Host{Name: fmt.Sprint(i), Class: Class(next(3)), Group: []string{"", "a", "b"}[next(3)]}
			for range next(5) {
				p := Port{Label{next(5), next(3)}, fmt.Sprint(next(switches)), next(9) == 8}
				if h.Ports = append(h.Ports, p); next(3) > 0 && p.Rail > 0 && p.Plane > 0 {
					h.Kind = append(h.Kind, p.Label)
				}
			}
			s.Hosts = append(s.Hosts, h)
		}
		for len(in) > 1 {
			s.Links = append(s.Links, Link{fmt.Sprint(next(switches)), fmt.Sprint(next(switches)), next(9) == 8})
		}
		for _, of := range []func(Site) (Answer, error){Cabled, Now} {
			a, err := of(s)
			if err != nil {
				continue
			}
			if (a.Word == No) != (len(a.Faults) > 0) || (a.Word == Open) != (a.Word != No && len(a.Missing) > 0) ||
				(a.Word == Yes) != (a.Kind != "") {
				t.Errorf("%s", a.text())
			}
			if a.Pairs != nil && a.Pairs.Good > a.Pairs.Of || a.Hosts != nil && a.Hosts.Good > a.Hosts.Of ||
				a.List != nil && a.List.None != "" && a.List.Moves != nil {
				t.Errorf("%s", a.text())
			}
		}
	})
}
