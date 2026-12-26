// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"errors"
	"fmt"
	"math/big"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// FuzzRead reads a fabric and its groups from bytes. What Read takes has figures that agree with each other.
func FuzzRead(f *testing.F) {
	f.Add([]byte{5, 1, 1, 1, 1, 1, 1, 0, 0, 1, 1, 2, 2, 6, 0, 1, 2, 3, 4, 5, 0, 1, 1, 0, 2, 3, 1, 0, 4, 5, 1, 0, 1, 2, 1,
		0, 3, 4, 1, 0, 5, 0, 1, 0})
	f.Add([]byte{7, 1, 2, 1, 2, 1, 2, 1, 2, 255, 4, 0, 2, 4, 6, 0, 1, 1, 0, 2, 3, 2, 0, 4, 5, 1, 0, 6, 7, 1, 1, 1, 3, 1, 0,
		3, 5, 9, 0, 5, 7, 1, 0})
	f.Fuzz(func(t *testing.T, in []byte) {
		next := func() int {
			if len(in) == 0 {
				return 0
			}
			b := in[0]
			in = in[1:]
			return int(b)
		}
		rate := func() *big.Rat { b := next(); return big.NewRat(int64(1+b%5), int64(1+b/50)) }
		var p topology.Parts
		n := 2 + next()%9
		for i := range n {
			p.Switches = append(p.Switches, topology.Switch{Name: fmt.Sprint(i), Level: next() % 4})
		}
		var told map[string]string
		if len(in) > 0 && in[0] < 200 {
			told = map[string]string{}
			for i := range n {
				told[fmt.Sprint(i)] = fmt.Sprint(next() % 4)
			}
		} else {
			next()
		}
		for i := range next() % 14 {
			p.Terminals = append(p.Terminals, topology.Terminal{Name: fmt.Sprint(i), Switch: fmt.Sprint(next() % n),
				Rate: rate(), Down: next()%8 == 7})
		}
		for len(in) > 0 {
			p.Links = append(p.Links, topology.Link{A: fmt.Sprint(next() % n), B: fmt.Sprint(next() % n), Rate: rate(),
				Down: next()%8 == 7})
		}
		d, err := Read(p, told)
		if err != nil {
			return
		}
		members := 0
		for _, g := range d.Groups {
			members += len(g)
		}
		if members != n || len(d.Groups) < 2 {
			t.Errorf("groups %v", d.Groups)
		}
		if d.Found && !d.Whole() {
			t.Errorf("found %v, and %+v", d.Groups, d.Misfits)
		}
		tp, err := d.Throughput()
		if err != nil {
			if pair, err := d.Pair(); err == nil && len(pair.CutOff) == 0 {
				t.Error("a pair without a throughput")
			}
			return
		}
		if tp.Low == nil || tp.Low.Sign() <= 0 || tp.Low.Cmp(tp.High) > 0 {
			t.Errorf("throughput from %v to %v", tp.Low, tp.High)
		}
		if pair, err := d.Pair(); err == nil && (pair.Minimal.Low != nil && pair.Minimal.Low.Cmp(pair.Minimal.High) > 0 ||
			tp.High.Cmp(pair.Any.High) > 0) {
			t.Errorf("a pair %+v, and all %+v", pair, tp)
		}
		if all, err := d.Neighbours(); err == nil && (all.Minimal.Low != nil && all.Minimal.Low.Cmp(all.Minimal.High) > 0 ||
			all.Any.Low.Cmp(all.Any.High) > 0) {
			t.Errorf("all groups %+v", all)
		} else if pair, err2 := d.Pair(); err == nil && (err2 != nil || pair.Minimal.High.Cmp(all.Minimal.High) > 0) {
			t.Errorf("a pair %+v, %v, and all groups %+v", pair, err2, all)
		}
		if b, err := d.Bisection(); err != nil || b.Low == nil || b.Low.Cmp(b.High) > 0 {
			t.Errorf("bisection %+v, %v", b, err)
		}
		minimal, err := d.Hops()
		if err != nil && !errors.Is(err, topology.ErrInput) {
			t.Error(err)
		}
		if shortest, err2 := d.Fabric.Hops(topology.AnyWay); err == nil && err2 == nil {
			var a, b int64 // switches over all pairs that both have
			for _, h := range minimal.Pairs {
				a += int64(h.Switches) * h.Pairs
			}
			for _, h := range shortest.Pairs {
				b += int64(h.Switches) * h.Pairs
			}
			if minimal.CutOff < shortest.CutOff || minimal.CutOff == shortest.CutOff && a < b {
				t.Errorf("minimal ways %+v, and shortest %+v", minimal, shortest)
			}
		}
	})
}

// FuzzPlan has designs that are what was wanted.
func FuzzPlan(f *testing.F) {
	f.Add(uint8(36), uint32(500), false, uint8(3), uint8(2), uint8(1), uint8(2), uint8(1), uint8(1))
	f.Add(uint8(20), uint32(0), true, uint8(0), uint8(1), uint8(1), uint8(3), uint8(2), uint8(1))
	f.Fuzz(func(t *testing.T, radix uint8, terminals uint32, spines bool, a, b, c, e, local, global uint8) {
		rate := func(x uint8) *big.Rat { return big.NewRat(1+int64(x%8), 2) }
		w := Want{Radix: int(radix % 40), Terminals: int64(terminals % 200000), Spines: spines,
			Rates: Rates{Local: rate(local), Global: rate(global)}}
		if a > 0 && b > 0 {
			w.Blocking = big.NewRat(int64(a), int64(b))
		}
		if c > 0 && e > 0 {
			w.Throughput = big.NewRat(int64(c), int64(e))
		}
		d, err := Plan(w)
		if err != nil {
			return
		}
		got, err := d.Figures()
		if err != nil || got.Radix > w.Radix || got.Terminals < w.Terminals ||
			w.Blocking != nil && (got.Blocking.Global.Cmp(w.Blocking) > 0 || got.Blocking.Local.Cmp(w.Blocking) > 0) ||
			w.Throughput != nil && (got.Throughput.Low == nil || got.Throughput.Low.Cmp(w.Throughput) < 0) {
			t.Errorf("%+v: %+v, %+v, %v", w, d, got, err)
		}
	})
}
