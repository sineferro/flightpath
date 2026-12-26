// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"maps"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
)

func TestPartitionsFile(t *testing.T) {
	got := string(partitionsFile([]partition.Keyed{
		{Key: 1, Name: "a;b\n#", Members: []partition.Member{{GUID: 0x10}, {GUID: 0x11, Full: true},
			{GUID: 0x12, Full: true, Index0: true}}},
		{Key: 2, Name: "none"},
		{Key: 0x7ffe, IPoIB: true, Members: []partition.Member{{GUID: 0x0200000000000001}}},
	}))
	const want = `Default=0x7fff, ipoib : ALL=full ;
0x0001 : 0x0000000000000010=limited ;
0x0001 : 0x0000000000000011=full ;
0x0001, indx0 : 0x0000000000000012=full ;
0x7ffe, ipoib : 0x0200000000000001=limited ;
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestPlaces(t *testing.T) {
	const port, other = partition.GUID(1), partition.GUID(2)
	in := func(first partition.PKey, keys ...partition.PKey) (all []partition.Keyed) {
		for _, key := range slices.Sorted(slices.Values(keys)) {
			all = append(all, partition.Keyed{Key: key, Members: []partition.Member{{GUID: port, Index0: key == first}}})
		}
		return all
	}
	upTo := func(n partition.PKey) (keys []partition.PKey) {
		for key := range n {
			keys = append(keys, key+1)
		}
		return keys
	}
	for _, c := range []struct {
		name    string
		first   []partition.Keyed
		then    [][]partition.Keyed
		used    int
		crowded bool
	}{
		{"a full table at the start", in(5, upTo(63)...), nil, 64, false},
		{"another first one in a full table", in(0, upTo(63)...), [][]partition.Keyed{in(5, upTo(63)...)}, 65, true},
		{"what is free is not taken", in(0, upTo(31)...), [][]partition.Keyed{in(0, 1), in(0, 1, 100)}, 33, true},
		{"all that a card has room for", in(0, upTo(30)...), [][]partition.Keyed{in(0, 1), in(0, 1, 100)}, 32, false},
		{"more than a card has room for", in(0, upTo(32)...), [][]partition.Keyed{in(0, upTo(33)...)}, 34, false},
		{"so few again that a card has room", in(0, upTo(32)...), [][]partition.Keyed{in(0, upTo(31)...)}, 33, true},
		{"what stays takes nothing", in(3, 3, 4), [][]partition.Keyed{in(3, 3, 4), in(3, 3)}, 3, false},
		{"the first one is so no more", in(3, 3, 4), [][]partition.Keyed{in(0, 3, 4)}, 4, false},
		{"one that was in none", nil, [][]partition.Keyed{in(0, 7)}, 2, false},
		{"one that leaves all and comes back", in(0, 7), [][]partition.Keyed{nil, in(0, 7)}, 3, false},
		{"more than there is room for", in(0, upTo(70)...), nil, 71, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var p keySlots
			p.take(c.first)
			for _, next := range c.then {
				p.take(next)
			}
			own := map[partition.GUID]bool{port: true}
			if p.used[port] != c.used || p.crowded(nil) != c.crowded || p.crowded(own) != c.crowded {
				t.Errorf("%d places are used, crowded %t", p.used[port], p.crowded(nil))
			}
			if p.crowded(map[partition.GUID]bool{other: true}) {
				t.Error("another port is crowded")
			}
			p.renewed(map[partition.GUID]bool{other: true})
			if p.crowded(nil) != c.crowded {
				t.Error("the places of another port were renewed")
			}
			p.renewed(own)
			if p.crowded(nil) {
				t.Error("it is crowded with new places")
			}
		})
	}
}

func TestReached(t *testing.T) {
	top, err := newTopology(cabled("a/hca0 leaf-1/p1", "b/hca0 leaf-2/p1", "c/hca0 leaf-2/p2", "leaf-1/p3 spine/p1",
		"leaf-2/p3 spine/p2"), adapterPorts, switchPorts)
	if err != nil {
		t.Fatal(err)
	}
	up := map[int]bool{0: true, 1: true, 2: true, 3: true, 4: true}
	for _, c := range []struct {
		out  int
		want []string
	}{
		{-1, []string{"a", "b", "c"}},
		{1, []string{"a", "c"}},
		{4, []string{"a"}},
		{0, []string{"a"}},
	} {
		in := maps.Clone(up)
		delete(in, c.out)
		got := top.reached(top.adapter(fabric.End{Enclosure: "a", Port: "hca0"}), in)
		want := map[partition.GUID]bool{}
		for _, name := range c.want {
			want[partition.GUID(guid(name+"/hca0")+1)] = true
		}
		if !maps.Equal(got, want) {
			t.Errorf("without cable %d it reaches %v, want %v", c.out, got, want)
		}
	}
}
