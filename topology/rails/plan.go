// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

const MaxRadix = 1 << 12

// Why there is no plan.
var (
	ErrShare   = errors.New("the rails on a leaf do not divide the rails")
	ErrNoRails = errors.New("all rails on one leaf are no rails")
	ErrNoRoom  = errors.New("a leaf has no room for a rail set")
	ErrTiers   = errors.New("more tiers are needed")
)

// Want is a fabric to plan, of alike switches and cables of one rate. With several planes, it is what each has. One rail is a
// tree without rails, whose hosts share no leaves by number.
type Want struct {
	Radix, Rails, Hosts int
	Blocking            *big.Rat // at most this, with all leaves full
	OnLeaf              int      // rails that share a leaf
	Others              int      // ports of each leaf for hosts without rails, used or to be used
	Planes              int      // 0 is 1
	Group               int      // hosts a group: more are not tried, and less only if a leaf takes less; 0 tries all sizes
	Equal               bool     // the same cables from a leaf to each spine
}

// Plan is one plane, but for Switches and Cables, which are those of all. All leaves are cabled alike.
type Plan struct {
	Group, Groups, Leaves int
	Up                    int
	Trunks                []int // the cables of each leaf to each spine
	Spines                int
	Switches, Cables      int
	Blocking, Throughput  *big.Rat // the first with the groups full, the second with the hosts that there are
}

func (w Want) check() (down int, err error) {
	if w.Radix < 2 || w.Radix > MaxRadix || w.Rails < 1 || w.Rails > MaxRails || w.Hosts < 1 || w.Hosts > MaxPorts ||
		w.Rails > 1 && w.Hosts > MaxHosts || w.OnLeaf < 1 || w.Others < 0 || w.Others > w.Radix ||
		w.Planes < 0 || w.Planes > MaxPlanes ||
		w.Group < 0 || w.Group > MaxHosts ||
		w.Blocking == nil || w.Blocking.Sign() <= 0 {
		return 0, bad("a plan from %+v", w)
	}
	// The ports down: floor(k b / (1 + b)).
	up := new(big.Rat).Add(w.Blocking, big.NewRat(1, 1))
	part := up.Mul(big.NewRat(int64(w.Radix), 1), up.Quo(w.Blocking, up))
	down = int(new(big.Int).Quo(part.Num(), part.Denom()).Int64()) - w.Others
	switch {
	case w.Rails%w.OnLeaf != 0:
		return 0, fmt.Errorf("rails: %w", ErrShare)
	case w.OnLeaf == w.Rails && w.Rails > 1:
		return 0, fmt.Errorf("rails: %w", ErrNoRails)
	case down < w.OnLeaf:
		return 0, fmt.Errorf("rails: %w", ErrNoRoom)
	}
	return down, nil
}

func ceil(a, b int) int { return (a + b - 1) / b }

// least is the fewest cables up for so many ports down.
func (w Want) least(ports int) int {
	u := new(big.Rat).Quo(big.NewRat(int64(ports), 1), w.Blocking)
	n, rest := new(big.Int).QuoRem(u.Num(), u.Denom(), new(big.Int))
	return max(1, int(n.Int64())+rest.Sign())
}

// Two is the plan of two tiers with the fewest switches, then the fewest cables, then the most even trunks, among those whose
// leaves are cabled alike. More cables up never save a switch unless trunks have to be equal.
func Two(w Want) (Plan, error) {
	down, err := w.check()
	if err != nil {
		return Plan{}, err
	}
	first, last := 1, min(down/w.OnLeaf, w.Hosts)
	if w.Group > 0 {
		last = min(w.Group, down/w.OnLeaf)
		first = last
	}
	var best []int // switches, cables up, whether trunks differ, groups; and with these the plan
	for m := first; m <= last; m++ {
		leaves := ceil(w.Hosts, m) * w.Rails / w.OnLeaf
		if leaves > w.Radix {
			continue
		}
		used, widest := m*w.OnLeaf+w.Others, w.Radix/leaves
		from, to := w.least(used), w.Radix-used
		for trunk := widest; trunk > 0 && (w.Equal || trunk == widest); trunk-- {
			spines := ceil(from, trunk)
			u := from
			if w.Equal {
				u = spines * trunk
			}
			key := []int{leaves + spines, leaves * u, min(1, u%spines), ceil(w.Hosts, m), m, leaves, u, spines}
			if u <= to && (best == nil || slices.Compare(key, best) < 0) {
				best = key
			}
		}
	}
	if best == nil {
		return Plan{}, fmt.Errorf("rails: %w", ErrTiers)
	}
	return w.plan(best[4], best[5], best[6], best[7]), nil
}

func (w Want) plan(group, leaves, up, spines int) Plan {
	planes := max(w.Planes, 1)
	p := Plan{Group: group, Groups: ceil(w.Hosts, group), Leaves: leaves, Up: up, Spines: spines,
		Switches: planes * (leaves + spines), Cables: planes * (w.Hosts*w.Rails + leaves*up),
		Blocking: big.NewRat(int64(group*w.OnLeaf+w.Others), int64(up)), Throughput: big.NewRat(1, 1)}
	for j := range spines {
		p.Trunks = append(p.Trunks, up/spines)
		if j < up%spines {
			p.Trunks[j]++
		}
	}
	// By the even spread, which needs only that the leaves are cabled alike. A leaf sends no more than all others can take.
	full, all := min(group, w.Hosts)*w.OnLeaf+w.Others, w.Hosts*w.Rails+leaves*w.Others
	if ports := min(full, all-full); ports > up {
		p.Throughput = big.NewRat(int64(up), int64(ports))
	}
	return p
}

// Pods is a plan of three tiers at 1:1, with equal trunks. Middle switches and cores are in as many sets as a pod has middle
// switches: the first of each pod are joined to the first set of cores.
type Pods struct {
	Leaves, Pods     int // all leaves
	Up, Trunk        int // of a leaf
	Middles          int // of a pod
	MiddleUp         int
	CoreTrunk        int
	Cores            int
	Switches, Cables int // of all planes
}

// Three has the fewest switches, then the fewest cables, for this group and pods of so many leaves. w.Group has to be told and
// w.Blocking to be 1.
func Three(w Want, pod int) (Pods, error) {
	down, err := w.check()
	if err != nil {
		return Pods{}, err
	}
	if w.Group < 1 || pod < 1 || pod > w.Radix || w.Blocking.Cmp(big.NewRat(1, 1)) != 0 {
		return Pods{}, bad("three tiers need a group, a pod and a blocking factor of 1")
	}
	m := min(w.Group, down/w.OnLeaf)
	used, leaves := m*w.OnLeaf+w.Others, ceil(w.Hosts, m)*w.Rails/w.OnLeaf
	pods, planes := ceil(leaves, pod), max(w.Planes, 1)
	var best *Pods
	for t := 1; 2*pod*t <= w.Radix; t++ {
		up := ceil(used, t) * t
		if up+used > w.Radix {
			continue
		}
		for c := 1; pods*c <= w.Radix; c++ {
			above := ceil(pod*t, c) * c
			if above+pod*t > w.Radix {
				continue
			}
			p := Pods{Leaves: leaves, Pods: pods, Up: up, Trunk: t, Middles: up / t, MiddleUp: above, CoreTrunk: c,
				Cores: up / t * above / c}
			p.Switches = planes * (leaves + pods*p.Middles + p.Cores)
			p.Cables = planes * (w.Hosts*w.Rails + leaves*up + pods*p.Middles*above)
			if best == nil || p.Switches < best.Switches || p.Switches == best.Switches && p.Cables < best.Cables {
				best = &p
			}
		}
	}
	if best == nil {
		return Pods{}, fmt.Errorf("rails: %w", ErrTiers)
	}
	return *best, nil
}
