// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"fmt"
	"slices"
)

const (
	virtualLanes = 16
	management   = 15 // VL15 has no credits, and a packet of data that a table puts there is dropped
	untold       = 0xFF
)

// Lane is a virtual lane of a channel.
type Lane struct {
	Channel
	VL int
}

// Cycle is lanes of which each may wait for the next, and the last for the first: a credit loop.
type Cycle struct {
	Lanes    []Lane
	Shortest bool // false where the search for a shorter one was given up
	Replies  bool // it is there only with the replies
	// NoTable is its switches without an SL2VL table. They count as having one lane, and the table that they have may break it.
	NoTable []string
}

// Deadlock looks for a cycle in the channel dependency graph of all ways between terminals: first with each packet at the level
// of its own way, and then with replies too, which go back at the level of the request. None, and no error, is proof that these
// ways cannot deadlock at these levels (Dally and Seitz 1987). By a switch without a table a cycle may be found that is none,
// and none is ever missed. A way that does not arrive counts as far as it goes: look at Faults first, as tables with holes may
// be free of cycles only for these.
func (n *Network) Deadlock() (*Cycle, error) {
	next, rows := make([][]int32, len(n.to)*virtualLanes), n.rows()
	for _, replies := range []bool{false, true} {
		if err := n.depend(next, rows, replies); err != nil {
			return nil, err
		}
		if in := trim(next); in != nil {
			c := n.shortest(next, in)
			c.Replies = replies
			for _, l := range c.Lanes {
				if s := l.From.Node; n.switches[n.index[s]].Lanes == nil && !slices.Contains(c.NoTable, s) {
					c.NoTable = append(c.NoTable, s)
				}
			}
			return c, nil
		}
		if n.sl == nil {
			break
		}
	}
	return nil, nil
}

// rows has the SL2VL table of each switch, by port out and then port in, as the ways to one LID leave by one port: a walk looks
// at a row at each step. What is not told has untold in it.
func (n *Network) rows() [][][virtualLanes]uint8 {
	all := make([][][virtualLanes]uint8, len(n.switches))
	for s, x := range n.switches {
		if x.Lanes == nil {
			continue
		}
		ports := n.ports(s)
		all[s] = make([][virtualLanes]uint8, ports*ports)
		for i := range all[s] {
			all[s][i][0] = untold
		}
		for at, row := range x.Lanes {
			if in, out := int(at[0]), int(at[1]); max(in, out) < ports {
				row[0] = min(row[0], management) // a caller may have 255 there
				all[s][out*ports+in] = row
			}
		}
	}
	return all
}

// ports is one more than the last port of a switch that has a cable.
func (n *Network) ports(s int) int {
	end := len(n.to)
	if s+1 < len(n.first) {
		end = int(n.first[s+1])
	}
	return end - int(n.first[s])
}

// depend adds to the lanes that each lane c*16+vl waits for.
func (n *Network) depend(next [][]int32, rows [][][virtualLanes]uint8, replies bool) error {
	// Behind a lane all packets of one level to one LID go the same way.
	seen := make([]uint16, len(next)*virtualLanes)
	work := 0
	for lid := uint16(1); lid <= MaxLID; lid++ {
		if n.owner[lid] < 0 {
			continue
		}
		for t, from := range n.terminals {
			if int32(t) == n.owner[lid] { // #nosec G115 -- MaxLID
				continue
			}
			for slid := from.LID; slid < from.LID+1<<from.LMC; slid++ {
				sl, known := uint8(0), true
				if n.sl != nil {
					if sl, known = n.sl(slid, lid); replies {
						sl, known = n.sl(lid, slid)
					}
				}
				if !known || sl >= virtualLanes {
					return fmt.Errorf("routes: %w: the service level from LID %d to %d", ErrNotTold, slid, lid)
				}
				if work++; work > maxWork {
					return fmt.Errorf("routes: %w: more than %d pairs and dependencies", ErrSize, maxWork)
				}
				in, before := int32(t), int32(-1) // #nosec G115 -- MaxLID
				for n.to[in] >= 0 {
					s := n.to[in]
					out, port, why := n.next(s, lid)
					if why != "" || n.to[out] < 0 {
						break
					}
					lane := int32(0)
					if rows[s] != nil {
						row := &rows[s][port*n.ports(int(s))+n.end[in].Port]
						if row[0] == untold {
							return fmt.Errorf("routes: %w: the lanes of %q from port %d to %d",
								ErrNotTold, n.switches[s].Name, n.end[in].Port, port)
						}
						lane = int32(row[sl])
					}
					if lane >= management {
						break
					}
					at := out*virtualLanes + lane
					if before >= 0 && !slices.Contains(next[before], at) {
						next[before] = append(next[before], at)
					}
					if seen[int(at)*virtualLanes+int(sl)] == lid {
						break
					}
					seen[int(at)*virtualLanes+int(sl)] = lid
					in, before = out, at
					work++
				}
				if n.sl == nil {
					break
				}
			}
		}
	}
	return nil
}

// trim takes away, one after the other, all that nothing leads to. What is left has the cycles, and nil is none.
func trim(next [][]int32) (left []bool) {
	into := make([]int32, len(next))
	for _, all := range next {
		for _, to := range all {
			into[to]++
		}
	}
	var free []int32
	for v, count := range into {
		if count == 0 {
			free = append(free, int32(v)) // #nosec G115 -- lanes
		}
	}
	for i := 0; i < len(free); i++ {
		for _, to := range next[free[i]] {
			if into[to]--; into[to] == 0 {
				free = append(free, to)
			}
		}
	}
	if len(free) == len(next) {
		return nil
	}
	left = slices.Repeat([]bool{true}, len(next))
	for _, v := range free {
		left[v] = false
	}
	return left
}

// shortest searches from each lane in turn for the shortest way back to it, and then takes that lane away.
func (n *Network) shortest(next [][]int32, left []bool) *Cycle {
	var best []int32
	back := make([]int32, len(next))
	work := 0
	for v := range next {
		if !left[v] {
			continue
		}
		if best != nil && work > maxSearch {
			break
		}
		start := int32(v) // #nosec G115 -- lanes
		reached := []int32{start}
		seen := map[int32]bool{}
		for depth, i := 1, 0; i < len(reached) && (best == nil || depth < len(best)) && !seen[start]; depth++ {
			for end := len(reached); i < end && !seen[start]; i++ {
				work += len(next[reached[i]])
				for _, to := range next[reached[i]] {
					if left[to] && !seen[to] {
						seen[to], back[to] = true, reached[i]
						reached = append(reached, to)
					}
				}
			}
		}
		if seen[start] {
			best = []int32{start}
			for at := back[start]; at != start; at = back[at] {
				best = append(best, at)
			}
		}
		left[v] = false
	}
	slices.Reverse(best[1:])
	c := &Cycle{Shortest: work <= maxSearch}
	for _, v := range best {
		c.Lanes = append(c.Lanes, Lane{n.named(v / virtualLanes), int(v % virtualLanes)})
	}
	return c
}
