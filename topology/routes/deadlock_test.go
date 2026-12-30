// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"errors"
	"math/rand/v2"
	"slices"
	"testing"
)

// around is a ring whose ways are the shortest, and on where both are as short.
func around(switches int) *build {
	b := ring(switches)
	b.used = map[string]int{}
	b.routes(func(_ string, _ int, ports []int) int { return ports[0] })
	return b
}

func identity() (row [16]uint8) {
	for i := range row {
		row[i] = uint8(i)
	}
	return row
}

// lanes gives all switches one row for all ports.
func (b *build) lanes(row [16]uint8) {
	for i := range b.Switches {
		all := map[[2]uint8][16]uint8{}
		for in := range uint8(10) {
			for out := range uint8(10) {
				all[[2]uint8{in, out}] = row
			}
		}
		b.Switches[i].Lanes = all
	}
}

func cycleOf(t *testing.T, p Parts) *Cycle {
	t.Helper()
	c, err := network(t, p).Deadlock()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDeadlock(t *testing.T) {
	b := around(5)
	c := cycleOf(t, b.Parts)
	if c == nil || !c.Shortest || len(c.Lanes) != 5 {
		t.Fatalf("a ring with one lane: %+v", c)
	}
	for i, l := range c.Lanes {
		if next := c.Lanes[(i+1)%5]; l.VL != 0 || l.To.Node != next.From.Node || l.From.Port != 2 {
			t.Errorf("%v is not followed by %v", l, next)
		}
	}
	// With a dateline between r4 and r0, what crosses it has service level 1. LIDs are 1 to 5 in turn.
	b.SL = func(slid, dlid uint16) (uint8, bool) {
		if d := int(slid) - int(dlid); max(d, -d) > 2 {
			return 1, true
		}
		return 0, true
	}
	if c := cycleOf(t, b.Parts); c == nil || !slices.Equal(c.NoTable, []string{"r0", "r1", "r2", "r3", "r4"}) {
		t.Errorf("levels without tables count as lanes, or the tables are not missed: %+v", c)
	}
	b.lanes(identity())
	if c := cycleOf(t, b.Parts); c != nil {
		t.Errorf("a ring with a dateline: %v", c)
	}
	b.lanes([16]uint8{3, 3})
	if c := cycleOf(t, b.Parts); c == nil || c.Lanes[0].VL != 3 || c.NoTable != nil {
		t.Errorf("both levels on one lane: %v", c)
	}
	// What goes to VL15 is dropped, so nothing of level 0 waits.
	b.lanes([16]uint8{15, 0})
	if c := cycleOf(t, b.Parts); c != nil {
		t.Errorf("packets that are dropped wait: %v", c)
	}
	if c := cycleOf(t, fatTree(4, 3, 3).Parts); c != nil {
		t.Errorf("up and down: %v", c)
	}
	b.SL = func(slid, dlid uint16) (uint8, bool) { return 0, slid != 2 }
	if _, err := network(t, b.Parts).Deadlock(); !errors.Is(err, ErrNotTold) {
		t.Errorf("a pair without a level: %v", err)
	}
	b.SL = func(slid, dlid uint16) (uint8, bool) { return 16, true }
	if _, err := network(t, b.Parts).Deadlock(); !errors.Is(err, ErrNotTold) {
		t.Errorf("level 16: %v", err)
	}
}

// One way round a ring of 3 only the ways of two cables wait: t0 to t2, t1 to t0 and t2 to t1. If the last has level 1, no cycle
// is closed. The answer to t1's request to t2 takes the same way as that one, at the level of the request.
func TestReplies(t *testing.T) {
	b := ring(3)
	b.lanes(identity())
	for _, c := range []struct {
		name           string
		one            [][2]uint16 // the LIDs from and to with level 1
		cycle, replies bool
	}{
		{"both ways", [][2]uint16{{3, 2}, {2, 3}}, false, false},
		{"one way", [][2]uint16{{3, 2}}, true, true},
		{"the other way", [][2]uint16{{2, 3}}, true, false},
	} {
		b.SL = func(slid, dlid uint16) (uint8, bool) {
			if slices.Contains(c.one, [2]uint16{slid, dlid}) {
				return 1, true
			}
			return 0, true
		}
		got := cycleOf(t, b.Parts)
		if (got != nil) != c.cycle || got != nil && (got.Replies != c.replies || len(got.Lanes) != 3 || got.Lanes[0].VL != 0) {
			t.Errorf("level 1 %s: %+v", c.name, got)
		}
	}
}

// A row that is used and missing is not lane 0, by which the cycle on lane 1 would be lost.
func TestMissingRow(t *testing.T) {
	b := ring(3)
	b.SL = func(_, _ uint16) (uint8, bool) { return 0, true }
	b.lanes([16]uint8{1})
	delete(b.Switches[0].Lanes, [2]uint8{1, 1})
	if c := cycleOf(t, b.Parts); c == nil || len(c.Lanes) != 3 || c.NoTable != nil {
		t.Errorf("a row that nothing uses: %+v", c)
	}
	delete(b.Switches[0].Lanes, [2]uint8{3, 2})
	if c, err := network(t, b.Parts).Deadlock(); !errors.Is(err, ErrNotTold) {
		t.Errorf("%+v, %v", c, err)
	}
	b.Switches[0].Lanes = nil
	if c := cycleOf(t, b.Parts); c == nil || !slices.Equal(c.NoTable, []string{"r0"}) {
		t.Errorf("a whole table: %+v", c)
	}
}

// Packets in a forwarding loop wait for each other too, though they never arrive.
func TestLoopIsACycle(t *testing.T) {
	b := fatTree(3, 2, 2)
	b.route("s0", 2, 1)
	b.route("l0", 2, 3)
	if c := cycleOf(t, b.Parts); c == nil || len(c.Lanes) != 2 {
		t.Errorf("%+v", c)
	}
}

// All lanes, levels and LMCs at random, against a graph made from the names and all its distances.
func TestDeadlockBySearch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(7, 8))
	free, bound, replies := 0, 0, 0
	for range 1500 {
		b := around(3 + r.IntN(4))
		if r.IntN(2) == 0 {
			b.used = map[string]int{"r0": 3, "r1": 3, "r2": 3}
			b.join("r0", "r2", "1")
			b.join("r1", "r0", "1")
		}
		if r.IntN(3) == 0 {
			b.Terminals[1].LID, b.Terminals[1].LMC = 100, 1
		}
		anyPort := func(_ string, _ int, ports []int) int { return ports[r.IntN(len(ports))] }
		b.routes(anyPort)
		var second []uint8 // the port of each switch for the second LID of terminal 1
		for _, s := range b.Switches {
			second = append(second, s.Table[2])
		}
		b.routes(anyPort)
		for i := range b.Switches {
			table := &b.Switches[i].Table
			*table = append(*table, slices.Repeat([]uint8{NoPort}, 110-len(*table))...)
			(*table)[100], (*table)[101] = (*table)[2], second[i]
		}
		level := map[[2]uint16]uint8{}
		if r.IntN(4) > 0 {
			b.SL = func(slid, dlid uint16) (uint8, bool) {
				k := [2]uint16{slid, dlid}
				if _, known := level[k]; !known {
					level[k] = uint8(r.IntN(2))
				}
				return level[k], true
			}
		}
		for i := range b.Switches {
			if r.IntN(4) > 0 {
				b.Switches[i].Lanes = map[[2]uint8][16]uint8{}
				for in := range uint8(6) {
					for out := range uint8(6) {
						b.Switches[i].Lanes[[2]uint8{in, out}] = [16]uint8{uint8(r.IntN(2)), uint8(r.IntN(2) + r.IntN(40)/39*14)}
					}
				}
			}
		}
		n := network(t, b.Parts)
		waits := waitsByName(t, n, b.Parts, false)
		least := shortestByFloyd(waits)
		alone := least > 0
		if !alone {
			waits = waitsByName(t, n, b.Parts, true)
			least = shortestByFloyd(waits)
		}
		c, err := n.Deadlock()
		if err != nil {
			t.Fatal(err)
		}
		if c == nil {
			if free++; least > 0 {
				t.Fatalf("there is a cycle of %d", least)
			}
			continue
		}
		if bound++; c.Replies {
			replies++
		}
		if !c.Shortest || len(c.Lanes) != least || c.Replies == alone {
			t.Fatalf("a cycle of %d, with replies only %v, and the shortest has %d, %v", len(c.Lanes), c.Replies, least, !alone)
		}
		for i, l := range c.Lanes {
			if !waits[l][c.Lanes[(i+1)%len(c.Lanes)]] {
				t.Fatalf("%v does not wait for the next", l)
			}
		}
	}
	if free < 100 || bound < 100 || replies < 50 {
		t.Errorf("%d free and %d not, of which %d with replies only", free, bound, replies)
	}
}

// A cycle of 3 is found after one of 4 that it shares nothing with.
func TestShorterLater(t *testing.T) {
	n := network(t, around(3).Parts)
	next := make([][]int32, len(n.to)*virtualLanes)
	for from, to := range []int32{1, 2, 3, 0, 5, 6, 4} {
		next[from] = []int32{to}
	}
	if c := n.shortest(next, trim(next)); len(c.Lanes) != 3 || !c.Shortest || c.Lanes[0].VL != 4 || c.Lanes[1].VL != 5 {
		t.Errorf("%+v", c)
	}
}

// waitsByName has what waits for what among requests, and with replies too, which go back at the level of the request.
func waitsByName(t *testing.T, n *Network, p Parts, replies bool) map[Lane]map[Lane]bool {
	waits := map[Lane]map[Lane]bool{}
	for a, from := range p.Terminals {
		for z, to := range p.Terminals {
			for i := range (1 << from.LMC) * (1 << to.LMC) {
				if a == z {
					continue
				}
				slid, path := from.LID+uint16(i>>to.LMC), i&(1<<to.LMC-1)
				way, err := n.Way(Flow{a, z, path})
				if err != nil {
					t.Fatal(err)
				}
				levels := []uint8{0}
				if p.SL != nil {
					sl, _ := p.SL(slid, to.LID+uint16(path))
					levels[0] = sl
					if sl, _ = p.SL(to.LID+uint16(path), slid); replies {
						levels = append(levels, sl)
					}
				}
				for _, sl := range levels {
					var before *Lane
					for i := 1; i < len(way)-1; i++ {
						l := Lane{Channel: way[i]}
						for _, s := range p.Switches {
							if s.Name == way[i].From.Node && s.Lanes != nil {
								l.VL = int(s.Lanes[[2]uint8{uint8(way[i-1].To.Port), uint8(way[i].From.Port)}][sl])
							}
						}
						if l.VL == 15 {
							break
						}
						if before != nil {
							if waits[*before] == nil {
								waits[*before] = map[Lane]bool{}
							}
							waits[*before][l] = true
						}
						before = &l
					}
				}
			}
		}
	}
	return waits
}

func shortestByFloyd(waits map[Lane]map[Lane]bool) int {
	number := map[Lane]int{}
	for a, all := range waits {
		number[a] = 0
		for b := range all {
			number[b] = 0
		}
	}
	size := 0
	for l := range number {
		number[l] = size
		size++
	}
	const far = 1 << 20
	d := make([][]int, size)
	for i := range d {
		d[i] = slices.Repeat([]int{far}, size)
	}
	for a, all := range waits {
		for b := range all {
			d[number[a]][number[b]] = 1
		}
	}
	least := far
	for k := range d {
		for i := range d {
			for j := range d {
				d[i][j] = min(d[i][j], d[i][k]+d[k][j])
			}
		}
	}
	for i := range d {
		least = min(least, d[i][i])
	}
	return least % far
}
