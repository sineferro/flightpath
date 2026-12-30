// SPDX-License-Identifier: Apache-2.0

package report

import (
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"regexp"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"
)

var change = regexp.MustCompile(`: change [a-z]`)

// judged holds a network that is made against the report on it: it is as it was meant to be, or the maker says what to change.
func judged(t testing.TB, a cabling.Ask) *cabling.Design {
	t.Helper()
	d, err := cabling.Make(a)
	if errors.Is(err, cabling.ErrAsk) && change.MatchString(err.Error()) {
		return nil
	} else if err != nil {
		t.Errorf("%+v: %v", a, err)
		return nil
	}
	d.Technology, d.Lanes = "NDR", 4
	if r := reported(t, Cabled("made", d)); !r.Met() {
		t.Errorf("%+v is made, and not as intended:\n%s", a, r.text(t))
	}
	return d
}

func drawn(r *rand.Rand) cabling.Ask {
	shapes := []string{cabling.FatTree, cabling.FatTree, cabling.FatTree, cabling.Classic, cabling.WithSpines}
	a := cabling.Ask{Shape: shapes[r.IntN(5)], Hosts: 1 + r.IntN(40), Radix: 3 + r.IntN(9)}
	switch {
	case a.Shape != cabling.FatTree:
		a.Adapters = r.IntN(3)
	case r.IntN(3) > 0:
		a.Rails, a.Group, a.Planes, a.Radix = 2+r.IntN(5), max(0, r.IntN(12)-4), 1+r.IntN(2), a.Radix+r.IntN(9)
		if a.Rails%2 == 0 {
			a.OnLeaf = r.IntN(min(3, a.Rails))
		}
	default:
		a.Adapters, a.Planes = r.IntN(4), 1+r.IntN(2)
	}
	if a.Rails > 0 && r.IntN(8) == 0 {
		a.Hosts = 1 + r.IntN(3)
	}
	if r.IntN(2) == 0 {
		a.Blocking = big.NewRat(1+r.Int64N(6), 1+r.Int64N(3))
	}
	return a
}

// Whatever is made is found as intended, or it is not made. In a dragonfly one cable less between groups is found too, also
// where ports of the groups stay over. With two or three groups that cannot always be told.
func TestMadeIsFound(t *testing.T) {
	t.Parallel()
	const asks, shards = 3000, 12
	for shard := range uint64(shards) {
		t.Run(fmt.Sprint(shard), func(t *testing.T) {
			t.Parallel()
			madeIsFound(t, rand.New(rand.NewPCG(shard, 5)), asks/shards)
		})
	}
}

func madeIsFound(t *testing.T, r *rand.Rand, asks int) {
	seen, over := map[string]int{}, 0
	for range asks {
		a := drawn(r)
		d := judged(t, a)
		if d == nil {
			continue
		}
		seen[d.Shape]++
		if d.Shape != cabling.Classic {
			continue
		}
		groups := map[string]bool{}
		for _, g := range d.Groups() {
			groups[g] = true
		}
		if free(d) {
			over++
		}
		group, between := d.Groups(), []int{}
		for i, c := range d.Cables {
			if g := group[c.A.Name]; g != "" && g != group[c.B.Name] {
				between = append(between, i)
			}
		}
		i := between[r.IntN(len(between))]
		d.Cables = slices.Delete(d.Cables, i, i+1)
		if got := reported(t, Cabled("cut", d)).Networks[0].Intended[0].Off; got != "1" && len(groups) > 3 {
			t.Errorf("%+v: %d groups with a cable less are off by %q", a, len(groups), got)
		}
	}
	if seen[cabling.FatTree] < asks/6 || seen[cabling.Classic] < asks/6 || over < asks/60 {
		t.Errorf("only %v were made, and %d dragonflies with ports over", seen, over)
	}
}

// free says whether switches of one kind have unlike numbers of cables between groups.
func free(d *cabling.Design) bool {
	group, cables, last := d.Groups(), map[string]int{}, d.Switches[len(d.Switches)-1].Level
	for _, c := range d.Cables {
		if a, b := group[c.A.Name], group[c.B.Name]; a != "" && a != b {
			cables[c.A.Name]++
			cables[c.B.Name]++
		}
	}
	numbers := map[int]bool{}
	for _, s := range d.Switches {
		if s.Level == last {
			numbers[cables[s.Name]] = true
		}
	}
	return len(numbers) > 1
}

// FuzzMade is the same for any parameters.
func FuzzMade(f *testing.F) {
	f.Add(uint8(0), uint8(1), uint8(6), uint8(0), uint8(42), uint8(1), uint8(1), uint8(0), uint8(0), uint8(1))
	f.Add(uint8(0), uint8(5), uint8(0), uint8(1), uint8(4), uint8(1), uint8(1), uint8(0), uint8(0), uint8(1))
	f.Add(uint8(1), uint8(200), uint8(0), uint8(0), uint8(12), uint8(0), uint8(0), uint8(0), uint8(0), uint8(1))
	f.Add(uint8(2), uint8(100), uint8(0), uint8(1), uint8(12), uint8(0), uint8(0), uint8(0), uint8(2), uint8(1))
	f.Fuzz(func(t *testing.T, shape, hosts, rails, adapters, radix, planes, onLeaf, group, part, whole uint8) {
		a := cabling.Ask{Shape: []string{cabling.FatTree, cabling.Classic, cabling.WithSpines}[shape%3], Hosts: int(hosts),
			Rails: int(rails % 9), Adapters: int(adapters % 4), Radix: int(radix % 48), Planes: int(planes % 4),
			OnLeaf: int(onLeaf % 4), Group: int(group)}
		if part > 0 && whole > 0 {
			a.Blocking = big.NewRat(int64(part), int64(whole))
		}
		judged(t, a)
	})
}
