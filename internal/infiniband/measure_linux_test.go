// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"errors"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/fabric"
)

func TestTheHighestLimitThatHolds(t *testing.T) {
	broken := errors.New("no socket")
	for _, c := range []struct {
		name string
		bad  int // the run that does not count
		err  error
		best int64
		runs int
	}{{"none", 0, nil, 0, 1}, {"the first alone", 5, nil, steps[0], 6}, {"all", 1000, nil, steps[len(steps)-1], 3 * len(steps)},
		{"it ends", 4, broken, 0, 4}} {
		var told []int64
		run := -1
		best, err := climb(func(int64) (fabric.Period, error) {
			if run++; run == c.bad {
				return fabric.Period{Verdict: fabric.CannotTell}, c.err
			}
			return fabric.Period{Verdict: fabric.Kept}, nil
		}, func(limit int64, _ fabric.Period) { told = append(told, limit) })
		if best != c.best || err != c.err || len(told) != c.runs || !slices.IsSorted(told) {
			t.Errorf("%s: it is %d, %v, after %d", c.name, best, err, told)
		}
	}
}

// How fast it is depends on the computer, and nothing here does.
func TestMeasureFillsEveryCable(t *testing.T) {
	p, err := measure(t.Context(), minLimit)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Cables) != 16 || p.Seconds < 1 {
		t.Errorf("%d directions carry something in %v seconds", len(p.Cables), p.Seconds)
	}
	for _, c := range p.Cables {
		if c.Packets == 0 || c.Lost != 0 || c.Limit != minLimit {
			t.Errorf("%+v", c)
		}
	}
	if len(p.CannotWait) != 0 {
		t.Error("these cannot wait:", p.CannotWait)
	}
}
