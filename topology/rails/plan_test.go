// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

func q(s string) *big.Rat {
	r, _ := new(big.Rat).SetString(s)
	return r
}

func want(radix, rails, hosts int, blocking string, onLeaf int) Want {
	return Want{Radix: radix, Rails: rails, Hosts: hosts, Blocking: q(blocking), OnLeaf: onLeaf}
}

func (p Plan) text() string {
	return fmt.Sprintf("%d x %d, %d leaves, up %d %v, %d spines, %d switches, %d cables, %s:1, %s",
		p.Groups, p.Group, p.Leaves, p.Up, p.Trunks, p.Spines, p.Switches, p.Cables, p.Blocking.RatString(),
		p.Throughput.RatString())
}

// cabled is a plan cable by cable: the hosts of each group fill its leaves, one leaf for each rail set, and others take a port
// more of each leaf.
func (p Plan) cabled(w Want) (Site, topology.Parts) {
	var s Site
	sets := w.Rails / w.OnLeaf
	for x := range w.Hosts {
		h := Host{Name: fmt.Sprintf("h%d", x+1), Class: Railed, Group: fmt.Sprintf("g%d", x/p.Group+1)}
		for i := range w.Rails {
			l := Label{i + 1, 1}
			h.Kind = append(h.Kind, l)
			h.Ports = append(h.Ports, Port{Label: l, Switch: fmt.Sprintf("l%d", x/p.Group*sets+i%sets+1)})
		}
		s.Hosts = append(s.Hosts, h)
	}
	for l := range p.Leaves {
		name := fmt.Sprintf("l%d", l+1)
		s.Switches = append(s.Switches, Switch{Name: name, Level: 1, Ports: w.Radix - p.Up})
		for o := range w.Others {
			s.Hosts = append(s.Hosts, Host{Name: fmt.Sprintf("o%d.%d", l, o), Class: Other, Ports: []Port{{Switch: name}}})
		}
		for j, n := range p.Trunks {
			for range n {
				s.Links = append(s.Links, Link{A: name, B: fmt.Sprintf("s%d", j+1)})
			}
		}
	}
	for j := range p.Trunks {
		s.Switches = append(s.Switches, Switch{Name: fmt.Sprintf("s%d", j+1), Level: 2})
	}
	return s, s.parts(false)
}

// fits holds a plan to its cables: the ports of each switch, the counts, what fabric makes of them, and the test of this package.
func fits(t *testing.T, p Plan, w Want) {
	t.Helper()
	s, parts := p.cabled(w)
	ports := map[string]int{}
	for _, l := range parts.Links {
		ports[l.A]++
		ports[l.B]++
	}
	for _, x := range parts.Terminals {
		ports[x.Switch]++
	}
	for name, n := range ports {
		if n > w.Radix {
			t.Errorf("%+v: %s has %d ports", w, name, n)
		}
	}
	planes := max(1, w.Planes)
	if cables := planes * (len(parts.Links) + len(parts.Terminals) - p.Leaves*w.Others); p.Cables != cables ||
		p.Switches != planes*len(parts.Switches) {
		t.Errorf("%+v: %s, and there are %d cables and %d switches a plane", w, p.text(), cables, len(parts.Switches))
	}
	f, err := topology.New(parts)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.Throughput(topology.UpDown); err != nil || exact(got.Bracket) != p.Throughput.RatString() {
		t.Errorf("%+v: %s has throughput %s, %v", w, p.text(), exact(got.Bracket), err)
	}
	worst := new(big.Rat)
	for _, s := range parts.Switches {
		if s.Level == 1 {
			if ratio, err := f.Blocking(s.Name); err != nil {
				t.Errorf("%+v: %v", w, err)
			} else if ratio.Cmp(worst) > 0 {
				worst = ratio
			}
		}
	}
	if worst.Cmp(p.Blocking) > 0 || w.Hosts >= p.Group && worst.Cmp(p.Blocking) != 0 {
		t.Errorf("%+v: %s has a leaf at %s", w, p.text(), worst.RatString())
	}
	if a := ask(t, s, Cabled); w.Rails > 1 && w.Hosts > 1 && p.Group > 1 && (a.Word != Yes || a.Kind != Optimized) {
		t.Errorf("%+v: %s", w, a.text())
	}
}

func TestPlans(t *testing.T) {
	with := func(w Want, change func(*Want)) Want {
		change(&w)
		return w
	}
	equal := func(w *Want) { w.Equal = true }
	for _, c := range []struct {
		name string
		want Want
		plan string
	}{
		{"full", want(8, 4, 8, "1", 1), "2 x 4, 8 leaves, up 4 [1 1 1 1], 4 spines, 12 switches, 64 cables, 1:1, 1"},
		{"3 to 1 on one spine", want(8, 2, 12, "3", 1), "2 x 6, 4 leaves, up 2 [2], 1 spines, 5 switches, 32 cables, 3:1, 1/3"},
		{"uneven trunks", want(64, 8, 31, "1", 1),
			"1 x 31, 8 leaves, up 31 [8 8 8 7], 4 spines, 12 switches, 496 cables, 1:1, 1"},
		{"equal trunks", with(want(64, 8, 31, "1", 1), equal),
			"1 x 31, 8 leaves, up 32 [8 8 8 8], 4 spines, 12 switches, 504 cables, 31/32:1, 1"},
		{"a manager on each leaf", with(want(64, 8, 31, "1", 1), func(w *Want) { w.Others = 1 }),
			"1 x 31, 8 leaves, up 32 [8 8 8 8], 4 spines, 12 switches, 504 cables, 1:1, 1"},
		{"racks of 17", with(want(64, 4, 136, "1", 1), func(w *Want) { w.Group = 17 }),
			"8 x 17, 32 leaves, up 17 [2 2 2 2 2 2 2 2 1], 9 spines, 41 switches, 1088 cables, 1:1, 1"},
		{"racks of 17, equal trunks", with(want(64, 4, 136, "1", 1), func(w *Want) { w.Group, w.Equal = 17, true }),
			"8 x 17, 32 leaves, up 18 [2 2 2 2 2 2 2 2 2], 9 spines, 41 switches, 1120 cables, 17/18:1, 1"},
		{"four rails on a leaf", want(144, 8, 23, "5/3", 4),
			"2 x 12, 4 leaves, up 29 [29], 1 spines, 5 switches, 300 cables, 48/29:1, 29/48"},
		{"a group that does not fit", with(want(144, 8, 23, "5/3", 4), func(w *Want) { w.Group = 23 }),
			"2 x 22, 4 leaves, up 53 [27 26], 2 spines, 6 switches, 396 cables, 88/53:1, 53/88"},
		{"smaller groups take fewer spines", want(64, 8, 100, "1", 1),
			"4 x 25, 32 leaves, up 25 [2 2 2 2 2 2 2 2 2 2 2 2 1], 13 spines, 45 switches, 1600 cables, 1:1, 1"},
		{"groups of 32", with(want(64, 8, 100, "1", 1), func(w *Want) { w.Group = 32 }),
			"4 x 32, 32 leaves, up 32 [2 2 2 2 2 2 2 2 2 2 2 2 2 2 2 2], 16 spines, 48 switches, 1824 cables, 1:1, 1"},
		{"equal trunks of 3 and not of 4", with(want(16, 2, 10, "1", 1), func(w *Want) { w.Group, w.Equal = 5, true }),
			"2 x 5, 4 leaves, up 6 [3 3], 2 spines, 6 switches, 44 cables, 5/6:1, 1"},
		{"a manager, and groups of 32", with(want(64, 8, 32, "1", 1), func(w *Want) { w.Group, w.Others = 32, 1 }),
			"2 x 31, 16 leaves, up 32 [4 4 4 4 4 4 4 4], 8 spines, 24 switches, 768 cables, 1:1, 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := Two(c.want)
			if err != nil || got.text() != c.plan {
				t.Errorf("got  %s, %v\nwant %s", got.text(), err, c.plan)
			}
			fits(t, got, c.want)
		})
	}
}

func TestNoPlan(t *testing.T) {
	for _, c := range []struct {
		want Want
		err  error
	}{
		{want(8, 4, 9, "1", 1), ErrTiers},
		{want(8, 4, 8, "1", 3), ErrShare},
		{want(8, 4, 8, "1", 4), ErrNoRails},
		{want(8, 2, MaxHosts+1, "1", 1), ErrInput},
		{want(3, 4, 2, "1", 2), ErrNoRoom},
		{want(MaxRadix+1, 4, 2, "1", 2), ErrInput},
		{want(8, 4, 2, "0", 2), ErrInput},
		{want(8, 4, 0, "1", 2), ErrInput},
	} {
		if p, err := Two(c.want); !errors.Is(err, c.err) {
			t.Errorf("%+v: %v, %v, want %v", c.want, p, err, c.err)
		}
	}
}

// The sizes that NVIDIA prints, on docs.nvidia.com:
//   - DGX SuperPOD H100, dgx-superpod/reference-architecture-scalable-infrastructure-h100/latest/network-fabrics.html,
//     which prints a node less for each size, as the fabric manager takes its place
//   - DGX SuperPOD B300 with XDR,
//     dgx-superpod/reference-architecture/scalable-infrastructure-b300-xdr/latest/dgx-superpod-architecture.html
//   - DGX SuperPOD GB200, dgx-superpod/reference-architecture-scalable-infrastructure-gb200/latest/network-fabrics.html
//   - DGX SuperPOD Vera Rubin NVL72, dgx-superpod-reference-architecture-with-dgx-vera-rubin-nvl72.pdf, table 3
//   - HGX B300, reference-architectures/hgx-ai-factory/network-logical-architecture.md, table 6
func TestPublished(t *testing.T) {
	for _, c := range []struct {
		page                  string
		radix, rails, onLeaf  int
		planes, group         int
		hosts, leaves, spines int // of all planes
		up                    int // cables of all leaves in all planes; 0 where the page has none
		trunk                 int // likewise
		found                 int // spines, where the rule needs fewer
	}{
		{"DGX SuperPOD H100, 1 unit", 64, 8, 1, 1, 32, 32, 8, 4, 256, 0, 0},
		{"DGX SuperPOD H100, 2 units", 64, 8, 1, 1, 32, 64, 16, 8, 512, 0, 0},
		{"DGX SuperPOD H100, 3 units", 64, 8, 1, 1, 32, 96, 24, 16, 768, 0, 0},
		{"DGX SuperPOD H100, 4 units", 64, 8, 1, 1, 32, 128, 32, 16, 1024, 0, 0},
		{"DGX SuperPOD B300 with XDR, 1 unit", 144, 8, 1, 1, 72, 72, 8, 4, 576, 0, 0},
		{"DGX SuperPOD B300 with XDR, 2 units", 144, 8, 1, 1, 72, 144, 16, 8, 1152, 0, 0},
		{"DGX SuperPOD B300 with XDR, 4 units", 144, 8, 1, 1, 72, 288, 32, 18, 2304, 0, 0},
		{"DGX SuperPOD B300 with XDR, 8 units", 144, 8, 1, 1, 72, 576, 64, 36, 4608, 0, 0},
		{"DGX SuperPOD B300 with XDR, 18 units", 144, 8, 1, 1, 72, 1296, 144, 72, 10368, 0, 0},
		{"DGX SuperPOD Vera Rubin NVL72, 2 units", 144, 4, 1, 2, 72, 288, 32, 18, 0, 0, 16},
		{"DGX SuperPOD Vera Rubin NVL72, 4 units", 144, 4, 1, 2, 72, 576, 64, 36, 0, 0, 0},
		{"DGX SuperPOD Vera Rubin NVL72, 8 units", 144, 4, 1, 2, 72, 1152, 128, 72, 0, 0, 0},
		{"DGX SuperPOD Vera Rubin NVL72, 18 units", 144, 4, 1, 2, 72, 2592, 288, 144, 0, 0, 0},
		{"HGX B300, 32 nodes", 128, 8, 2, 2, 32, 32, 8, 4, 0, 32, 0},
		{"HGX B300, 64 nodes", 128, 8, 2, 2, 32, 64, 16, 8, 0, 16, 0},
		{"HGX B300, 128 nodes", 128, 8, 2, 2, 32, 128, 32, 16, 0, 8, 0},
	} {
		w := want(c.radix, c.rails, c.hosts, "1", c.onLeaf)
		w.Planes, w.Group = c.planes, c.group
		p, err := Two(w)
		if err != nil {
			t.Fatalf("%s: %v", c.page, err)
		}
		w.Group = 0
		if free, err := Two(w); err != nil || free.text() != p.text() {
			t.Errorf("%s, with groups of any size: %s, %v, and not %s", c.page, free.text(), err, p.text())
		}
		spines := cmp.Or(c.found, c.spines)
		up := p.Leaves * p.Up * c.planes
		if p.Leaves*c.planes != c.leaves || p.Spines*c.planes != spines || c.up > 0 && up != c.up ||
			c.trunk > 0 && p.Trunks[0] != c.trunk {
			t.Errorf("%s: %s, printed %+v", c.page, p.text(), c)
		}
	}
}

// cabled is three tiers cable by cable, a pod's leaves one after the other.
func (p Pods) cabled(ports int) topology.Parts {
	var s Site
	join := func(a, b string, n int) {
		for range n {
			s.Links = append(s.Links, Link{A: a, B: b})
		}
	}
	each := p.MiddleUp / p.CoreTrunk
	for c := range p.Cores {
		s.Switches = append(s.Switches, Switch{Name: fmt.Sprintf("c%d", c), Level: 3})
	}
	for pod := range p.Pods {
		for m := range p.Middles {
			name := fmt.Sprintf("m%d.%d", pod, m)
			s.Switches = append(s.Switches, Switch{Name: name, Level: 2})
			for c := range each {
				join(name, fmt.Sprintf("c%d", m*each+c), p.CoreTrunk)
			}
		}
	}
	for l := range p.Leaves {
		name := fmt.Sprintf("l%d", l)
		s.Switches = append(s.Switches, Switch{Name: name, Level: 1})
		for m := range p.Middles {
			join(name, fmt.Sprintf("m%d.%d", l*p.Pods/p.Leaves, m), p.Trunk)
		}
		for h := range ports {
			s.Hosts = append(s.Hosts, Host{Name: fmt.Sprintf("h%d.%d", l, h), Ports: []Port{{Switch: name}}})
		}
	}
	return s.parts(false)
}

// DGX SuperPOD GB200, table of the compute fabric: 18 trays a rack, 8 leaves a pod, a rail a pod. The page has 6 spines a
// pod with trunks of 3, which is the fewest with equal trunks and no cables to spare. The fewest switches are others.
func TestThree(t *testing.T) {
	for _, c := range []struct {
		units, leaves, spines, cores int // as printed
		fewest                       Pods
	}{
		{2, 64, 48, 18, Pods{64, 8, 20, 4, 5, 32, 8, 20, 124, 1152 + 1280 + 1280}},
		{4, 128, 96, 36, Pods{128, 16, 20, 4, 5, 32, 4, 40, 248, 2304 + 2560 + 2560}},
		{8, 256, 192, 72, Pods{256, 32, 20, 4, 5, 32, 2, 80, 496, 4608 + 5120 + 5120}},
		{16, 512, 384, 144, Pods{512, 64, 20, 4, 5, 32, 1, 160, 992, 9216 + 10240 + 10240}},
	} {
		w := Want{Radix: 64, Rails: 4, Hosts: 144 * c.units, Blocking: one, OnLeaf: 1, Group: 18}
		printed := tried(w, 8, false)
		if printed.Leaves != c.leaves || printed.Pods*printed.Middles != c.spines || printed.Cores != c.cores ||
			printed.Up != 18 || printed.Trunk != 3 || printed.MiddleUp != 24 {
			t.Errorf("%d units: %+v", c.units, printed)
		}
		got, err := Three(w, 8)
		if err != nil || got != c.fewest {
			t.Errorf("%d units: %+v, %v, want %+v", c.units, got, err, c.fewest)
		}
		if c.units > 4 {
			continue
		}
		for _, p := range []Pods{printed, got} {
			parts := p.cabled(18)
			ports := map[string]int{}
			for _, l := range parts.Links {
				ports[l.A]++
				ports[l.B]++
			}
			if len(parts.Links)+len(parts.Terminals) != p.Cables || len(parts.Switches) != p.Switches ||
				slices.ContainsFunc(keys(ports), func(s string) bool { return ports[s] > 64 }) {
				t.Errorf("%+v has %d cables, %d switches", p, len(parts.Links)+len(parts.Terminals), len(parts.Switches))
			}
			f, err := topology.New(parts)
			if err != nil {
				t.Fatal(err)
			}
			if tp, err := f.Throughput(topology.UpDown); err != nil || exact(tp.Bracket) != "1" {
				t.Errorf("%+v: %v, %v", p, tp, err)
			}
		}
	}
	w := Want{Radix: 64, Rails: 4, Hosts: 144 * 17, Blocking: one, OnLeaf: 1, Group: 18}
	if p, err := Three(w, 8); !errors.Is(err, ErrTiers) {
		t.Errorf("a pod more than a core has ports: %+v, %v", p, err)
	}
	w.Blocking = q("2")
	if p, err := Three(w, 8); !errors.Is(err, ErrInput) {
		t.Errorf("at 2:1: %+v, %v", p, err)
	}
}

// Of all cablings with alike leaves, none that passes the traffic has fewer switches, or as many and fewer cables.
func TestFewest(t *testing.T) {
	plans := 0
	for _, radix := range []int{4, 6, 7, 8} {
		for _, shape := range [][2]int{{1, 1}, {2, 1}, {3, 1}, {4, 2}} {
			for _, ratio := range []string{"1", "3/2", "2", "3"} {
				for hosts := 1; hosts <= 12; hosts++ {
					w := want(radix, shape[0], hosts, ratio, shape[1])
					best := [2]int{1 << 30}
					for m := 1; m*w.OnLeaf < radix; m++ {
						ports := m * w.OnLeaf
						leaves := (hosts + m - 1) / m * w.Rails / w.OnLeaf
						for up := 1; up+ports <= radix; up++ {
							if big.NewRat(int64(ports), int64(up)).Cmp(w.Blocking) > 0 {
								continue
							}
							// The spines that a leaf's cables need if none has more than its ports allow, one by one.
							spines, left := 0, up
							for take := radix / leaves; left > 0 && take > 0; spines++ {
								left -= take
							}
							if key := [2]int{leaves + spines, leaves * up}; left <= 0 && slices.Compare(key[:], best[:]) < 0 {
								best = key
							}
						}
					}
					p, err := Two(w)
					if err != nil {
						if best[0] < 1<<30 || !errors.Is(err, ErrTiers) && !errors.Is(err, ErrNoRoom) {
							t.Errorf("%+v: %v, and there is one with %v", w, err, best)
						}
						continue
					}
					if got := [2]int{p.Switches, p.Cables - hosts*w.Rails}; got != best {
						t.Errorf("%+v: %s, and there is one with %v", w, p.text(), best)
					}
					if plans++; hosts%5 == 0 {
						fits(t, p, w)
					}
				}
			}
		}
	}
	if plans < 200 {
		t.Errorf("only %d plans", plans)
	}
}

// tried is the fewest switches, and then the fewest cables, of all counts of cables up and all trunks, for a rail on each leaf.
// Without spare no switch has more cables up than ports in use below. It has no switches where there is none.
func tried(w Want, pod int, spare bool) (best Pods) {
	leaves := (w.Hosts + w.Group - 1) / w.Group * w.Rails
	pods := (leaves + pod - 1) / pod
	for up := w.Group; up+w.Group <= w.Radix && (spare || up == w.Group); up++ {
		for trunk := 1; trunk <= up; trunk++ {
			for above := pod * trunk; above+pod*trunk <= w.Radix && (spare || above == pod*trunk); above++ {
				for c := 1; c <= above; c++ {
					if up%trunk != 0 || above%c != 0 || pods*c > w.Radix {
						continue
					}
					middles := up / trunk
					p := Pods{Leaves: leaves, Pods: pods, Up: up, Trunk: trunk, Middles: middles, MiddleUp: above, CoreTrunk: c,
						Cores: middles * above / c, Switches: leaves + pods*middles + middles*above/c,
						Cables: w.Rails*w.Hosts + leaves*up + pods*middles*above}
					if best.Switches == 0 || slices.Compare([]int{p.Switches, p.Cables}, []int{best.Switches, best.Cables}) < 0 {
						best = p
					}
				}
			}
		}
	}
	return best
}

func TestFewestOfThree(t *testing.T) {
	plans := 0
	for _, radix := range []int{4, 6, 8, 10, 12} {
		for group := 1; group <= radix/2; group++ {
			for pod := 1; pod <= 4; pod++ {
				for _, hosts := range []int{1, 7, 12, 30} {
					w := want(radix, 2, hosts, "1", 1)
					w.Group = group
					best := tried(w, pod, true)
					p, err := Three(w, pod)
					if (err == nil) != (best.Switches > 0) || p.Switches != best.Switches || p.Cables != best.Cables {
						t.Errorf("%+v in pods of %d: %+v, %v, want %+v", w, pod, p, err, best)
					}
					if err == nil {
						plans++
					}
				}
			}
		}
	}
	if plans < 50 {
		t.Errorf("only %d plans", plans)
	}
}

func FuzzPlan(f *testing.F) {
	f.Add(uint16(64), uint8(8), uint16(128), uint8(1), uint8(1), uint8(1), uint8(0), uint8(1),
		uint16(32), uint16(32), false)
	f.Add(uint16(8), uint8(4), uint16(9), uint8(3), uint8(2), uint8(2), uint8(1), uint8(2),
		uint16(0), uint16(4), true)
	f.Fuzz(func(t *testing.T, radix uint16, rails uint8, hosts uint16, over, under, onLeaf, others, planes uint8,
		group, leaves uint16, equal bool,
	) {
		w := Want{Radix: int(radix % 300), Rails: int(rails), Hosts: int(hosts), OnLeaf: int(onLeaf), Others: int(others),
			Blocking: big.NewRat(int64(over), int64(under)+1), Planes: int(planes), Group: int(group), Equal: equal}
		check := func(p Plan, err error) {
			if err != nil {
				return
			}
			trunks := 0
			for _, n := range p.Trunks {
				trunks += n
			}
			if p.Leaves > w.Radix || trunks != p.Up || p.Group*w.OnLeaf+w.Others+p.Up > w.Radix ||
				p.Leaves*p.Trunks[0] > w.Radix ||
				p.Groups*p.Group < w.Hosts || p.Throughput.Cmp(one) > 0 {
				t.Errorf("%+v: %s", w, p.text())
			}
		}
		p, err := Two(w)
		if check(p, err); err == nil && p.Blocking.Cmp(w.Blocking) > 0 {
			t.Errorf("%+v: %s", w, p.text())
		}
		w.Blocking = one
		if p, err := Three(w, int(leaves)); err == nil && (p.Pods*p.CoreTrunk > w.Radix || p.Up%p.Trunk != 0 ||
			int(leaves)*p.Trunk+p.MiddleUp > w.Radix || p.Pods*int(leaves) < p.Leaves) {
			t.Errorf("%+v: %+v", w, p)
		}
	})
}
