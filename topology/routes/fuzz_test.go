// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"bytes"
	"math/big"
	"slices"
	"testing"
)

// FuzzRead has nothing that a reader takes stop what comes after it.
func FuzzRead(f *testing.F) {
	f.Add([]byte(topologyText), []byte(tablesText), []byte(lanesText), []byte(pathsText))
	for _, name := range []string{"ring-dfsssp", "lmc"} {
		d := kept(f, name)
		f.Add(d["topology"], d["tables"], d["lanes"], d["paths"])
	}
	f.Fuzz(func(t *testing.T, topology, tables, lanes, paths []byte) {
		p, err := ReadTopology(bytes.NewReader(topology))
		if err != nil {
			return
		}
		ReadTables(bytes.NewReader(tables), &p)
		ReadLanes(bytes.NewReader(lanes), &p)
		ReadPaths(bytes.NewReader(paths), &p)
		n, err := New(p)
		if err != nil {
			return
		}
		for range n.Faults() {
			break
		}
		n.Deadlock()
	})
}

// FuzzWays has tables that say anything. A way is what following them step by step gives, and fair rates fill no cable too much
// and leave each flow a bottleneck.
func FuzzWays(f *testing.F) {
	f.Add([]byte{3, 1, 1, 1, 0, 1, 1, 1, 2, 2, 2, 0, 1, 2, 3, 3, 2, 1, 1, 2, 3, 0, 1, 1, 2, 2, 0})
	f.Add([]byte{5, 2, 0, 1, 2, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 0, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 1, 1, 1, 4, 4, 4, 0, 1, 1, 2})
	f.Fuzz(func(t *testing.T, in []byte) {
		next := func(n int) int {
			if len(in) == 0 {
				return 0
			}
			b := int(in[0]) % n
			in = in[1:]
			return b
		}
		rates := []string{"1", "2", "3/7"}
		b := &build{}
		name := func(i int) string { return string(rune('a' + i)) }
		switches := 1 + next(6)
		for i := range switches {
			b.add(name(i), next(3), rates[next(3)])
		}
		for range next(10) {
			if x, y := next(switches), next(switches); x != y {
				b.join(name(x), name(y), rates[next(3)])
			}
		}
		for i := range switches {
			for d := range b.Terminals {
				b.route(name(i), d, next(8))
			}
		}
		n := network(t, b.Parts)
		faults := map[[2]string]bool{}
		for f := range n.Faults() {
			if f.Why != Detour {
				faults[[2]string{f.From, f.To}] = true
			}
		}
		var flows []Flow
		for a := range b.Terminals {
			for z := range b.Terminals {
				if a == z {
					continue
				}
				way, err := n.Way(Flow{From: a, To: z})
				if (err != nil) != faults[[2]string{n.end[a].Node, b.Terminals[z].Name}] {
					t.Fatalf("from %d to %d: %v, and the faults are %v", a, z, err, faults)
				}
				if (err == nil) != b.arrives(n.end[a].Node, z) {
					t.Fatalf("from %d to %d: %v, %v", a, z, way, err)
				}
				if err == nil {
					flows = append(flows, slices.Repeat([]Flow{{From: a, To: z}}, next(3))...)
				}
			}
		}
		fair, err := n.Fair(flows)
		if err != nil {
			t.Fatal(err)
		}
		all := columns(t, n, b.Parts, flows)
		for _, c := range all {
			if sumOf(fair.Rates, c.flows).Cmp(c.capacity) > 0 {
				t.Fatal("a cable has too much")
			}
		}
		for i, neck := range fair.Bottlenecks {
			c := all[neck]
			if sumOf(fair.Rates, c.flows).Cmp(c.capacity) != 0 ||
				slices.ContainsFunc(c.flows, func(g int) bool { return fair.Rates[g].Cmp(fair.Rates[i]) > 0 }) {
				t.Fatal("no bottleneck")
			}
		}
		if len(flows) > 0 {
			l, err := n.Load(slices.Values(flows))
			if err != nil || slices.MinFunc(fair.Rates, (*big.Rat).Cmp).Cmp(l.Equal()) != 0 {
				t.Fatalf("the slowest has not %v, %v", l, err)
			}
		}
		if _, err := n.Deadlock(); err != nil {
			t.Fatal(err)
		}
	})
}

// arrives follows the tables by the names for as many steps as there are switches.
func (b *build) arrives(at string, d int) bool {
	for range b.Switches {
		port := int(b.Switches[b.at[at]].Table[d+1])
		to := ""
		for _, c := range b.Cables {
			if c.A == (End{at, port}) {
				to = c.B.Node
			} else if c.B == (End{at, port}) {
				to = c.A.Node
			}
		}
		if _, isSwitch := b.at[to]; !isSwitch {
			return to == b.Terminals[d].Name
		}
		at = to
	}
	return false
}
