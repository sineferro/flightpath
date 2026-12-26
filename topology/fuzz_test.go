// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"fmt"
	"math/big"
	"testing"
)

// FuzzNew reads a fabric from bytes, names that nobody has and rates of all sizes among them. What New takes has figures that
// agree with each other.
func FuzzNew(f *testing.F) {
	f.Add([]byte{3, 1, 1, 2, 4, 0, 1, 1, 1, 1, 1, 2, 0, 2, 1, 1, 2, 1})
	f.Add([]byte{5, 1, 1, 2, 2, 3, 9, 0, 1, 1, 1, 2, 0, 3, 1, 1, 4, 1, 2, 5, 1, 3, 5, 2})
	f.Add([]byte{2, 0, 1, 2, 0, 1, 1, 200, 0, 1, 255})
	f.Fuzz(func(t *testing.T, in []byte) {
		next := func() int {
			if len(in) == 0 {
				return 0
			}
			b := in[0]
			in = in[1:]
			return int(b)
		}
		rate := func() *big.Rat {
			switch b := next(); {
			case b == 255:
				return nil
			case b > 250:
				return new(big.Rat).SetFrac64(int64(b)<<54, 1+int64(next())<<50)
			default:
				return big.NewRat(int64(b), int64(1+next()%7))
			}
		}
		var p Parts
		switches := 1 + next()%8
		for i := range switches {
			s := Switch{Name: fmt.Sprint(i), Level: next() % 5}
			for range next() % 3 {
				s.Ports = append(s.Ports, Ports{next(), rate(), next()%2 == 0})
			}
			p.Switches = append(p.Switches, s)
		}
		for i := range next() % 12 {
			p.Terminals = append(p.Terminals, Terminal{fmt.Sprint(i), fmt.Sprint(next() % (switches + 1)), rate(), next()%8 == 7})
		}
		for len(in) > 0 {
			a, b := fmt.Sprint(next()%switches), fmt.Sprint(next()%(switches+1))
			p.Links = append(p.Links, Link{a, b, rate(), next()%8 == 7})
		}
		got, err := New(p)
		if err != nil {
			return
		}
		report(got)
		var above [2]*big.Rat
		for _, w := range []Ways{AnyWay, UpDown} {
			b, err := got.Bisection(w)
			if err == nil && b.Low == nil || err == nil && (b.Low.Sign() < 0 || b.Low.Cmp(b.High) > 0) {
				t.Errorf("bisection from %v to %v", b.Low, b.High)
			}
			tp, err := got.Throughput(w)
			if err == nil && (tp.Low.Sign() <= 0 || tp.Low.Cmp(tp.High) > 0 || tp.High.Cmp(one) > 0) {
				t.Errorf("throughput from %v to %v", tp.Low, tp.High)
			}
			if all := rest(got, nil); len(all) > 1 {
				if l, err := got.Flow(w, all[:len(all)/2], all[len(all)/2:]); err == nil {
					above[w] = l.Rate
					if l.Share().Cmp(one) > 0 || l.Rate.Sign() < 0 {
						t.Errorf("flow %+v", l)
					}
				}
			}
		}
		if above[UpDown] != nil && above[UpDown].Cmp(above[AnyWay]) > 0 {
			t.Errorf("%v up and down and %v by any way", above[UpDown], above[AnyWay])
		}
	})
}
