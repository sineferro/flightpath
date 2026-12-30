// SPDX-License-Identifier: Apache-2.0

package report

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/dragonfly"
)

// changes is the score of a network, 0 for one that is right and -1 where there is no number. A repair that does not mend is an
// error.
func changes(t testing.TB, told Told) int {
	t.Helper()
	n, err := netOf(told)
	if err != nil {
		t.Fatal(err)
	}
	if n.stray+n.astray == 0 && n.right(t, n.parts) {
		return 0
	}
	r, ok := n.repair()
	if !ok {
		return -1
	}
	mended := n.parts
	mended.Links = slices.Clone(n.placed)
	rate := n.parts.Links[len(n.parts.Links)-1].Rate
	mended.Switches = slices.Clone(mended.Switches)
	for i, s := range mended.Switches { // a slow cable is mended with its ports
		mended.Switches[i].Ports = slices.Clone(s.Ports)
		for j := range s.Ports {
			mended.Switches[i].Ports[j].Rate = rate
		}
	}
	for _, c := range r.Out {
		i := slices.IndexFunc(mended.Links, func(l topology.Link) bool { return pair(l.A, l.B) == pair(c[0], c[1]) })
		if i < 0 {
			t.Fatal("no such cable to take away", c)
		}
		mended.Links = slices.Delete(mended.Links, i, i+1)
	}
	for _, c := range r.In {
		mended.Links = append(mended.Links, topology.Link{A: c[0], B: c[1], Rate: rate})
	}
	if !n.right(t, mended) {
		t.Errorf("%+v does not mend it", r)
	}
	return n.astray + max(n.stray+len(r.Out), len(r.In))
}

// right is the rule of the packages.
func (n *net) right(t testing.TB, p topology.Parts) bool {
	t.Helper()
	if n.told.Want.Shape == cabling.Classic {
		d, err := dragonfly.Read(p, n.groups)
		if err != nil {
			t.Fatal(err)
		}
		return d.Whole()
	}
	all := pieces(p)
	for _, piece := range all {
		f, err := topology.New(piece)
		if err != nil {
			t.Fatal(err)
		}
		if tree, _ := f.FatTree(); !tree.Proved {
			return false
		}
	}
	return len(all) <= max(1, n.planes())
}

// faulty is a network of which cables between switches are put wrong.
type faulty struct {
	Told
	level map[string]int
	group map[string]string
	free  map[string][]string // ports without a cable
}

func faultless(d *cabling.Design) *faulty {
	d.Technology, d.Lanes = "NDR", 4
	f := &faulty{Cabled("net", d), map[string]int{}, d.Groups(), map[string][]string{}}
	used := map[string]bool{}
	for _, c := range f.Cables {
		used[c.A], used[c.B] = true, true
	}
	for _, s := range f.Switches {
		f.level[s.Name] = s.Level
		for _, p := range s.Ports {
			if !used[p.Name] && p.Joins == Switches {
				f.free[s.Name] = append(f.free[s.Name], p.Name)
			}
		}
	}
	return f
}

func (f *faulty) plug(s string) string {
	free := f.free[s]
	f.free[s] = free[:len(free)-1]
	return free[len(free)-1]
}

func (f *faulty) between() (all []int) {
	for i, c := range f.Cables {
		if f.level[switchOf(c.A)] > 0 {
			all = append(all, i)
		}
	}
	return all
}

// fault has a cable be missing, too many, or at a wrong switch by an end or both.
func (f *faulty) fault(r *rand.Rand) string {
	all := f.between()
	i := all[r.IntN(len(all))]
	any := func(but string) string {
		for {
			if s := f.Switches[r.IntN(len(f.Switches))].Name; s != but && len(f.free[s]) > 0 {
				return s
			}
		}
	}
	c := f.Cables[i].Cable
	switch r.IntN(5) {
	case 0:
		f.Cables = slices.Delete(f.Cables, i, i+1)
		return fmt.Sprint(c, " missing; ")
	case 1:
		a := any("")
		f.Cables = append(f.Cables, Link{Cable: Cable{f.plug(a), f.plug(any(a))}})
		return fmt.Sprint(f.Cables[len(f.Cables)-1].Cable, " too many; ")
	case 2:
		a := any("")
		f.Cables[i].Cable = Cable{f.plug(a), f.plug(any(a))}
	case 3:
		f.Cables[i].B = f.plug(any(switchOf(c.A)))
	default: // at a switch of the same kind
		for s := ""; ; {
			if s = any(switchOf(c.A)); f.level[s] == f.level[switchOf(c.B)] {
				f.Cables[i].B = f.plug(s)
				break
			}
		}
	}
	return fmt.Sprint(c, " at ", f.Cables[i].Cable, "; ")
}

// untold has no port say what it is for.
func (f *faulty) untold() {
	for _, s := range f.Switches {
		for i := range s.Ports {
			s.Ports[i].Joins = Any
		}
	}
}

// more puts in so many cables, at most, that leave a dragonfly right, some at a time.
func (f *faulty) more(r *rand.Rand, tries int) (all string) {
	t := &testing.T{}
	for range tries {
		var put []Link
		for range 1 + r.IntN(4) {
			a, b := f.Switches[r.IntN(len(f.Switches))].Name, f.Switches[r.IntN(len(f.Switches))].Name
			if f.group[a] != f.group[b] && f.level[a] == f.level[b] {
				put = append(put, Link{Cable: Cable{f.plug(a), f.plug(b)}})
			}
		}
		before := f.Cables
		f.Cables = append(slices.Clone(before), put...)
		if n, _ := netOf(f.Told); n.right(t, n.parts) {
			all += fmt.Sprint(put)
			continue
		}
		f.Cables = before
		for _, c := range put {
			for _, p := range []string{c.A, c.B} {
				f.free[switchOf(p)] = append(f.free[switchOf(p)], p)
			}
		}
	}
	return all
}

// one says whether a single change mends it.
func (f *faulty) one(t testing.TB) bool {
	t.Helper()
	n, err := netOf(f.Told)
	if err != nil {
		t.Fatal(err)
	}
	if n.stray+n.astray > 0 {
		return false
	}
	p, rate := n.parts, n.parts.Links[0].Rate
	for i := range n.placed {
		p.Links = slices.Delete(slices.Clone(n.placed), i, i+1)
		if n.right(t, p) {
			return true
		}
	}
	for i, a := range p.Switches {
		for _, b := range p.Switches[:i] {
			put := topology.Link{A: a.Name, B: b.Name, Rate: rate}
			if p.Links = append(slices.Clone(n.placed), put); a.Level != b.Level && a.Level+b.Level != 3 {
				continue
			} else if n.right(t, p) {
				return true
			}
			for j := range n.placed {
				p.Links = slices.Clone(n.placed)
				if p.Links[j] = put; n.right(t, p) {
					return true
				}
			}
		}
	}
	return false
}

// anyDragonfly and anyTree have ports to spare.
func anyDragonfly(t testing.TB, r *rand.Rand) *faulty {
	t.Helper()
	for {
		d := dragonfly.Design{Groups: 4 + r.IntN(6), Routers: 2 + r.IntN(4), Terminals: 1, Trunk: 1 + r.IntN(2),
			Global: 1 + r.IntN(5), Spines: r.IntN(2) * (1 + r.IntN(4))}
		if n, err := cabling.Dragonfly(d, 40); err == nil {
			f := faultless(&cabling.Design{Network: n, Shape: cabling.Classic})
			if r.IntN(2) == 0 {
				f.untold()
			}
			return f
		}
	}
}

func anyTree(t testing.TB, r *rand.Rand) *faulty {
	t.Helper()
	for {
		planes := 1 + r.IntN(2)
		ask := cabling.Ask{Hosts: 12 + r.IntN(50), Radix: 6 + r.IntN(6), Adapters: planes, Planes: planes}
		if d, err := cabling.Make(ask); err == nil {
			for i := range d.Switches {
				d.Switches[i].Ports += 4
			}
			return faultless(d)
		}
	}
}

// One fault is one change in whatever is made, and two are two at most. A cable that is missing is always seen.
func TestFaultsOfTheMade(t *testing.T) {
	t.Parallel()
	for kind, draw := range map[string]func(testing.TB, *rand.Rand) *faulty{"dragonfly": anyDragonfly, "tree": anyTree} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r, seen := rand.New(rand.NewPCG(7, 1)), map[int]int{}
			for range 400 {
				f, wrong := draw(t, r), 1+r.IntN(2)
				if n := changes(t, f.Told); n != 0 {
					t.Fatalf("%d changes for what was made", n)
				}
				if wrong > len(f.between())/4 {
					continue
				}
				what := ""
				for range wrong {
					what += f.fault(r)
				}
				n := changes(t, f.Told)
				if seen[n]++; n < 0 || n > wrong || n == 0 && wrong == 1 && strings.Contains(what, "missing") {
					t.Errorf("%d changes for %d switches with %s", n, len(f.Switches), what)
				}
				r.Shuffle(len(f.Cables), func(i, j int) { f.Cables[i], f.Cables[j] = f.Cables[j], f.Cables[i] })
				r.Shuffle(len(f.Switches), func(i, j int) { f.Switches[i], f.Switches[j] = f.Switches[j], f.Switches[i] })
				if again := changes(t, f.Told); again != n {
					t.Errorf("%d changes, and %d in another order, with %s", n, again, what)
				}
			}
			if seen[1] < 50 || seen[2] < 50 {
				t.Error("too few faults", seen)
			}
		})
	}
}

// Where some groups have a cable more, a repair always mends too, and few are larger than they have to be.
func TestFaultsOfTheUnlike(t *testing.T) {
	t.Parallel()
	r, above, all := rand.New(rand.NewPCG(7, 2)), 0, 0
	for range 500 {
		f, wrong, what := anyDragonfly(t, r), 1+r.IntN(2), ""
		if f.more(r, 12) == "" {
			continue
		}
		for range wrong {
			what += f.fault(r)
		}
		n := changes(t, f.Told)
		if all++; n > wrong || n < 0 {
			above++
		} else if n == 2 && len(f.Switches) < 11 && f.one(t) {
			above++
		}
	}
	if t.Logf("%d of %d above", above, all); above > 12 || all < 200 {
		t.Errorf("%d of %d are above the least, which is more than it was", above, all)
	}
}

// joined is a dragonfly with these cables between groups, by group and router from 0.
func joined(t testing.TB, groups, routers int, cables string) *faulty {
	t.Helper()
	n, err := cabling.Dragonfly(dragonfly.Design{Groups: groups, Routers: routers, Terminals: 1, Trunk: 1, Global: groups}, 40)
	if err != nil {
		t.Fatal(err)
	}
	group := n.Groups()
	n.Cables = slices.DeleteFunc(n.Cables, func(c cabling.Cable) bool {
		return group[c.A.Name] != "" && group[c.A.Name] != group[c.B.Name]
	})
	router := func(g, r byte) string { return fmt.Sprintf("group-%d-router-%d", g-'0'+1, r-'0'+1) }
	f := faultless(&cabling.Design{Network: n, Shape: cabling.Classic})
	for _, c := range strings.Fields(cables) {
		times := 1
		if ends, more, is := strings.Cut(c, "x"); is {
			c, times = ends, int(more[0]-'0')
		}
		for range times {
			f.join(router(c[0], c[2]), router(c[4], c[6]))
		}
	}
	return f
}

func (f *faulty) join(a, b string) {
	f.Cables = append(f.Cables, Link{Cable: Cable{f.plug(a), f.plug(b)}})
}

// at has the first cable between two switches.
func (f *faulty) at(t testing.TB, a, b string) int {
	t.Helper()
	i := slices.IndexFunc(f.Cables, func(c Link) bool { return pair(switchOf(c.A), switchOf(c.B)) == pair(a, b) })
	if i < 0 {
		t.Fatal("no cable from", a, "to", b)
	}
	return i
}

func (f *faulty) cut(t testing.TB, a, b string) {
	t.Helper()
	i := f.at(t, a, b)
	f.Cables = slices.Delete(f.Cables, i, i+1)
}

func laidOut(t testing.TB, d dragonfly.Design, radix int) *faulty {
	t.Helper()
	n, err := cabling.Dragonfly(d, radix)
	if err != nil {
		t.Fatal(err)
	}
	return faultless(&cabling.Design{Network: n, Shape: cabling.Classic})
}

// lose takes a switch out of the file, with its cables and hosts, or only its cables to switches.
func (f *faulty) lose(name string, whole bool) {
	hosts := map[string]bool{}
	f.Cables = slices.DeleteFunc(f.Cables, func(c Link) bool {
		if host := switchOf(c.A); f.level[host] == 0 && switchOf(c.B) == name && whole {
			hosts[host] = true
			return true
		} else if f.level[host] == 0 {
			return false
		}
		return switchOf(c.A) == name || switchOf(c.B) == name
	})
	if whole {
		f.Hosts = slices.DeleteFunc(f.Hosts, func(h Host) bool { return hosts[h.Name] })
		f.Switches = slices.DeleteFunc(f.Switches, func(s Switch) bool { return s.Name == name })
	}
}

func TestDragonflyRepairs(t *testing.T) {
	t.Parallel()
	const (
		six = "0.0-1.0 1.0-2.0x2 0.1-2.1 0.0-3.0x2 2.0-3.0 1.1-3.1x2 0.1-4.0 1.0-4.0 3.0-4.0 0.1-4.1 2.1-4.1 3.1-4.1 0.0-5.0 " +
			"2.0-5.0 4.0-5.0 4.1-5.0 0.1-5.1 1.1-5.1 2.1-5.1 3.1-5.1"
		five = "0.0-1.1x2 0.1-2.0 1.0-2.1 1.0-3.0 1.1-3.0 0.0-3.1 2.0-3.1x2 0.1-4.0x2 2.1-4.0 1.0-4.1 2.1-4.1"
	)
	nine := dragonfly.Design{Groups: 9, Routers: 4, Terminals: 2, Trunk: 1, Global: 2}
	four := dragonfly.Design{Groups: 5, Routers: 4, Terminals: 1, Trunk: 1, Global: 4}
	deep := dragonfly.Design{Groups: 5, Routers: 3, Terminals: 1, Trunk: 1, Global: 6}
	three := dragonfly.Design{Groups: 5, Routers: 3, Terminals: 1, Trunk: 1, Global: 2}
	left := dragonfly.Design{Groups: 5, Routers: 2, Terminals: 1, Trunk: 1, Global: 3}
	small := dragonfly.Design{Groups: 5, Routers: 2, Terminals: 1, Trunk: 1, Global: 2}
	spined := dragonfly.Design{Groups: 4, Routers: 4, Spines: 4, Terminals: 2, Trunk: 1, Global: 2}
	extra := func(n int, port func(f *faulty, s string) string) *faulty {
		f := laidOut(t, nine, 10)
		for i := range n {
			a, b := fmt.Sprintf("group-%d-router-1", 2*i+1), fmt.Sprintf("group-%d-router-1", 2*i+2)
			f.Cables = append(f.Cables, Link{Cable: Cable{port(f, a), port(f, b)}})
		}
		return f
	}
	untold := func(f *faulty) *faulty {
		f.untold()
		return f
	}
	do := func(f *faulty, change func(f *faulty)) *faulty {
		change(f)
		return f
	}
	forHosts := func(f *faulty, s string) string { // a host's, which goes
		i := slices.IndexFunc(f.Cables, func(c Link) bool { return switchOf(c.B) == s && f.level[switchOf(c.A)] == 0 })
		p := f.Cables[i]
		f.Cables = slices.Delete(f.Cables, i, i+1)
		f.Hosts = slices.DeleteFunc(f.Hosts, func(h Host) bool { return h.Name == switchOf(p.A) })
		return p.B
	}
	crowd := func(f *faulty) { // cables of group 1 go to group 2 and to no other
		for group, n := range []int{3: 1, 4: 2, 5: 3} {
			for i := range f.Cables {
				c := &f.Cables[i]
				if n > 0 && f.group[switchOf(c.A)] == "group-1" && f.group[switchOf(c.B)] == fmt.Sprint("group-", group) {
					c.B = f.plug(fmt.Sprintf("group-2-router-%d", (group+n)%4+1))
					n--
				}
			}
		}
	}
	two := func(f *faulty) {
		f.cut(t, "group-4-router-1", "group-5-router-2")
		f.join("group-4-router-1", "group-1-router-2")
		f.join("group-2-router-2", "group-4-router-1")
	}
	for name, c := range map[string]struct {
		f    *faulty
		want int
	}{
		"unlike pairs":                       {joined(t, 6, 2, six), 0},
		"one more":                           {joined(t, 6, 2, six+" 3.0-4.0"), 1},
		"other unlike pairs":                 {joined(t, 5, 2, five+" 3.0-4.1"), 0},
		"one in a wrong group":               {joined(t, 5, 2, five+" 1.0-2.1"), 1},
		"many of one group in another":       {do(laidOut(t, four, 40), crowd), 6},
		"one missing and two on empty ports": {do(laidOut(t, small, 12), two), 1},
		"four on empty ports":                {extra(4, (*faulty).plug), 0},
		"one on empty ports":                 {extra(1, (*faulty).plug), 0},
		"one where no port is told":          {untold(extra(1, (*faulty).plug)), 1},
		"two where no port is told":          {untold(extra(2, (*faulty).plug)), 2},
		"one at ports for hosts":             {extra(1, forHosts), 1},
		"four at ports for hosts":            {extra(4, forHosts), 4},
		"one where one port stays over": {do(laidOut(t, left, 5),
			func(f *faulty) { f.join("group-1-router-1", "group-2-router-1") }), 0},
		"a right one at a port for hosts": {do(laidOut(t, nine, 10), func(f *faulty) {
			f.Cables[f.at(t, "group-1-router-1", "group-2-router-4")].A = forHosts(f, "group-1-router-1")
		}), 1},
		"one at a port for hosts and one missing": {do(laidOut(t, nine, 10), func(f *faulty) {
			f.Cables[f.at(t, "group-1-router-1", "group-2-router-4")].A = forHosts(f, "group-1-router-1")
			f.cut(t, "group-3-router-1", "group-4-router-4")
		}), 2},
		"one at a port for hosts that its router needs": {do(laidOut(t, three, 8), func(f *faulty) {
			i := slices.IndexFunc(f.Cables, func(c Link) bool {
				return switchOf(c.A) == "group-1-router-2" && f.group[switchOf(c.B)] > "group-1"
			})
			f.Cables[i].A = f.plug("group-1-router-3")
			f.Cables = append(f.Cables, Link{Cable: Cable{forHosts(f, "group-1-router-2"), f.plug("group-2-router-1")}})
		}), 1},
		"one at wrong routers by both ends": {do(laidOut(t, deep, 40), func(f *faulty) {
			i := f.at(t, "group-1-router-3", "group-4-router-2")
			f.Cables[i].Cable = Cable{f.plug("group-1-router-1"), f.plug("group-4-router-3")}
		}), 1},
		"a router gone":         {do(laidOut(t, nine, 10), func(f *faulty) { f.lose("group-1-router-1", true) }), -1},
		"a router of no cables": {do(laidOut(t, nine, 10), func(f *faulty) { f.lose("group-1-router-1", false) }), -1},
		"a spine gone":          {do(laidOut(t, spined, 12), func(f *faulty) { f.lose("group-1-spine-1", true) }), -1},
		"one at a leaf and one too many": {do(laidOut(t, spined, 9), func(f *faulty) {
			f.join("group-1-leaf-1", "group-1-leaf-2")
			f.join("group-1-spine-1", "group-1-spine-2")
		}), 2},
		"one at a leaf": {do(laidOut(t, spined, 12), func(f *faulty) {
			f.Cables[f.at(t, "group-1-spine-1", "group-2-spine-1")].B = f.plug("group-2-leaf-1")
		}), 1},
		"one at a leaf and one missing": {do(laidOut(t, spined, 12), func(f *faulty) {
			f.Cables[f.at(t, "group-1-spine-1", "group-2-spine-1")].B = f.plug("group-2-leaf-1")
			f.cut(t, "group-1-spine-2", "group-2-spine-2")
		}), 2},
		"a slow one in a trunk": {do(laidOut(t, dragonfly.Design{Groups: 5, Routers: 4, Terminals: 2, Trunk: 3, Global: 1}, 12),
			func(f *faulty) {
				slow := f.Cables[f.at(t, "group-1-router-1", "group-1-router-2")].A
				for _, s := range f.Switches {
					for i := range s.Ports {
						if s.Ports[i].Name == slow {
							s.Ports[i].Technology = "HDR"
						}
					}
				}
			}), 1},
	} {
		t.Run(name, func(t *testing.T) {
			got := changes(t, c.f.Told)
			if off := reported(t, c.f.Told).Networks[0].Intended[0].Off; got != c.want || off != fmt.Sprint(c.want) && got >= 0 ||
				off != "" && got < 0 {
				t.Errorf("%d changes and off by %q, want %d", got, off, c.want)
			}
		})
	}
}

// Each cable that is missing is one, and each two that changed places are two at most, or one where that mends it.
func TestTreeRepairs(t *testing.T) {
	t.Parallel()
	for _, ask := range []cabling.Ask{{Hosts: 14, Radix: 11}, {Hosts: 45, Radix: 8}, {Hosts: 42, Radix: 6}, {Hosts: 29, Radix: 7},
		{Hosts: 30, Radix: 6}} {
		ask.Adapters = 1
		d, err := cabling.Make(ask)
		if err != nil {
			t.Fatal(err)
		}
		f := faultless(d)
		cables, all := f.Cables, f.between()
		for n, i := range all {
			if f.Cables = slices.Delete(slices.Clone(cables), i, i+1); changes(t, f.Told) != 1 {
				t.Errorf("%+v: %d changes without %v", ask, changes(t, f.Told), cables[i])
			}
			for m := n + 1; m < len(all); m += 1 + len(all)/9 {
				f.Cables = slices.Clone(cables)
				a, b := &f.Cables[i], &f.Cables[all[m]]
				if a.B, b.B = b.B, a.B; f.level[switchOf(a.A)] != f.level[switchOf(b.A)] {
					continue
				}
				if got := changes(t, f.Told); got < 0 || got > 2 {
					t.Errorf("%+v: %d changes with %v and %v", ask, got, *a, *b)
				}
			}
		}
	}
	d, err := cabling.Make(cabling.Ask{Hosts: 45, Radix: 8, Adapters: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range []int{2, 3} {
		for _, whole := range []bool{true, false} {
			f := faultless(d)
			f.lose(f.Switches[slices.IndexFunc(f.Switches, func(s Switch) bool { return s.Level == level })].Name, whole)
			if got := changes(t, f.Told); got != -1 {
				t.Errorf("%d changes without a switch of level %d", got, level)
			}
		}
	}
}

// Planes that are unlike are each mended by itself.
func TestUnlikePlanes(t *testing.T) {
	var told Told
	for n, hosts := range []int{9, 20} {
		d, err := cabling.Make(cabling.Ask{Hosts: hosts, Radix: 8, Adapters: 1})
		if err != nil {
			t.Fatal(err)
		}
		more := faultless(d).Told
		name := func(s *string) { *s = fmt.Sprint("p", n, "-", *s) }
		for i := range more.Hosts {
			name(&more.Hosts[i].Name)
			more.Hosts[i].Ports[0].Plane = n + 1
			name(&more.Hosts[i].Ports[0].Name)
		}
		for i := range more.Switches {
			name(&more.Switches[i].Name)
			for j := range more.Switches[i].Ports {
				name(&more.Switches[i].Ports[j].Name)
			}
		}
		for i := range more.Cables {
			name(&more.Cables[i].A)
			name(&more.Cables[i].B)
		}
		more.Hosts, more.Switches = append(told.Hosts, more.Hosts...), append(told.Switches, more.Switches...)
		more.Cables = append(told.Cables, more.Cables...)
		told = more
	}
	if n := changes(t, told); n != 0 {
		t.Errorf("%d changes as made", n)
	}
	told.Cables = told.Cables[:len(told.Cables)-1]
	if n := changes(t, told); n != 1 {
		t.Errorf("%d changes without a cable", n)
	}
}

// 751 of 18000 cables between groups are moved. To work that out takes no time that anybody would see.
func TestManyChanges(t *testing.T) {
	t.Parallel()
	d := dragonfly.Design{Groups: 5, Routers: 8, Terminals: 1, Trunk: 1, Global: 900}
	f, r, moved := laidOut(t, d, 2000), rand.New(rand.NewPCG(1, 2)), 0
	for i := range f.Cables {
		c := &f.Cables[i]
		if moved < 751 && f.group[switchOf(c.A)] == "group-1" && f.group[switchOf(c.B)] > "group-2" && r.IntN(6) == 0 {
			c.B = f.plug(fmt.Sprintf("group-2-router-%d", 1+r.IntN(8)))
			moved++
		}
	}
	if n := changes(t, f.Told); moved != 751 || n < 600 || n > 751 {
		t.Errorf("%d changes for %d", n, moved)
	}
}

// The counts that docs/math give of repairs which are larger than the damage. `make repairs` prints them.
func TestRepairCounts(t *testing.T) {
	t.Parallel()
	tries, _ := strconv.Atoi(os.Getenv("FLIGHTPATH_REPAIRS"))
	if tries == 0 {
		t.Skip("FLIGHTPATH_REPAIRS says how many networks to damage")
	}
	for _, c := range []struct {
		name   string
		draw   func(testing.TB, *rand.Rand) *faulty
		wrong  int
		unlike bool
	}{
		{"trees", anyTree, 1, false}, {"trees", anyTree, 2, false},
		{"dragonflies", anyDragonfly, 1, false}, {"dragonflies", anyDragonfly, 2, false},
		{"dragonflies with unlike pairs", anyDragonfly, 1, true}, {"dragonflies with unlike pairs", anyDragonfly, 2, true},
	} {
		t.Run(fmt.Sprintf("%s, %d wrong", c.name, c.wrong), func(t *testing.T) {
			t.Parallel()
			r, all, small, single, sizes := rand.New(rand.NewPCG(1, uint64(c.wrong))), 0, 0, 0, map[int]int{}
			for all < tries {
				f := c.draw(t, r)
				if c.wrong > len(f.between())/4 || c.unlike && f.more(r, 12) == "" {
					continue
				}
				what := ""
				for range c.wrong {
					what += f.fault(r)
				}
				all++
				n := changes(t, f.Told)
				if sizes[n]++; n < 0 {
					t.Logf("no repair for %d switches with %s", len(f.Switches), what)
				}
				if n == 2 && c.wrong == 2 && len(f.Switches) < 11 {
					if small++; f.one(t) {
						single++
					}
				}
			}
			above := 0
			for n, times := range sizes {
				if n > c.wrong {
					above += times
				}
			}
			t.Logf("%d of %d repairs are larger than the damage; changes and how often: %v", above, all, sizes)
			t.Logf("of %d repairs with two changes in networks of 10 switches at most, %d could do with one", small, single)
		})
	}
}
