// SPDX-License-Identifier: Apache-2.0

package tunnel

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

const name = "node-1/eth0"

func pattern(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i * 7 / 3)
	}
	return b
}

// split gives the parts of a frame as they are read.
func split(t testing.TB, frame []byte, number uint32) (all []Datagram) {
	Split(frame, ID(name), 5, number, func(b []byte) {
		d, err := Parse(bytes.Clone(b))
		if err != nil || d.Kind != Part || d.Port != ID(name) || d.Run != 5 {
			t.Fatalf("a part is read as %+v, %v", d, err)
		}
		all = append(all, d)
	})
	return all
}

func TestFrames(t *testing.T) {
	for size, parts := range map[int]int{0: 0, 1: 1, partSize: 1, partSize + 1: 2, 1514: 2, 9018: 8, MaxFrame: 8,
		MaxFrame + 1: 0} {
		want := pattern(size)
		all := split(t, want, 9)
		if len(all) != parts {
			t.Errorf("a frame of %d bytes has %d parts, not %d", size, len(all), parts)
		}
		for range 5 {
			rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
			var f Frames
			for i, d := range all {
				got := f.Add(d)
				if i < parts-1 && f.Add(d) != nil || (got != nil) != (i == parts-1) || got != nil && !bytes.Equal(got, want) {
					t.Fatalf("part %d of %d gives %d bytes of %d", i, parts, len(got), size)
				}
			}
		}
	}
}

func TestAFrameThatLostAPartIsLost(t *testing.T) {
	var f Frames
	first, second := pattern(3000), bytes.Repeat([]byte("s"), 3000)
	lost := split(t, first, 1)
	f.Add(lost[0])
	f.Add(lost[2])
	for i, d := range split(t, second, 1+slots) { // which has its place
		if got := f.Add(d); (got != nil) != (i == 2) || got != nil && !bytes.Equal(got, second) {
			t.Errorf("part %d gives %d bytes", i, len(got))
		}
	}
	// The parts of others may come between.
	one, other := split(t, first, 40), split(t, second, 41)
	var got [][]byte
	for i := range one {
		got = append(got, f.Add(one[i]), f.Add(other[i]))
	}
	got = slices.DeleteFunc(got, func(b []byte) bool { return b == nil })
	if len(got) != 2 || !bytes.Equal(got[0], first) || !bytes.Equal(got[1], second) {
		t.Errorf("%d frames came of two that are mixed", len(got))
	}
}

func TestParse(t *testing.T) {
	hello := SayHello(name, 7)
	if d, err := Parse(hello); err != nil || d.Kind != Hello || d.Name != name || d.Port != ID(name) || d.Run != 7 {
		t.Errorf("a hello is %+v, %v", d, err)
	}
	answer := SayAnswer(3, 8, Unlinked)
	if d, err := Parse(answer); err != nil || d.Kind != Answer || d.Status != Unlinked || d.Port != 3 || d.Run != 8 {
		t.Errorf("an answer is %+v, %v", d, err)
	}
	if len(answer) > len(SayHello("a/b", 7)) {
		t.Error("an answer is longer than what it answers")
	}
	part := func(index, count byte, size int) []byte {
		b := append(begin(nil, Part, 1, 1, 1, 0, 0), make([]byte, size)...)
		b[24], b[25] = index, count
		return b
	}
	change := func(b []byte, at int, to byte) []byte { b = bytes.Clone(b); b[at] = to; return b }
	for what, b := range map[string][]byte{
		"nothing":             nil,
		"a header alone":      hello[:header],
		"another magic":       change(hello, 0, 0),
		"another version":     change(hello, 2, version+1),
		"no kind":             change(hello, 3, 0),
		"a kind too many":     change(hello, 3, byte(Part)+1),
		"a name of another":   change(hello, header, 'N'),
		"a long name":         SayHello(strings.Repeat("n", MaxName+1), 1),
		"no status":           SayAnswer(1, 1, 0),
		"a status too many":   SayAnswer(1, 1, Unlinked+1),
		"more after a status": append(bytes.Clone(answer), 0),
		"no parts":            part(0, 0, 10),
		"a part too many":     part(8, 9, 10),
		"a part after all":    part(2, 2, partSize),
		"a short part":        part(0, 2, partSize-1),
		"a long part":         part(0, 1, partSize+1),
	} {
		if d, err := Parse(b); err == nil {
			t.Errorf("%s is read as %+v", what, d)
		}
	}
	for _, size := range []int{3, len(hello), MaxSize + 1} { // whose length and rest may be anything
		b := append(change(hello, 2, version+1), make([]byte, MaxSize)...)[:size]
		if _, err := Parse(b); err != ErrVersion {
			t.Errorf("%d bytes of another version: %v", size, err)
		}
	}
	for _, b := range [][]byte{part(7, 8, 1), part(0, 2, partSize), SayHello(strings.Repeat("n", MaxName), 1)} {
		if _, err := Parse(b); err != nil {
			t.Errorf("what is just right is not read: %v", err)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(SayHello(name, 1), SayAnswer(1, 1, Joined))
	Split(pattern(1500), 1, 1, 1, func(b []byte) { f.Add(bytes.Clone(b), bytes.Clone(b)) })
	f.Fuzz(func(t *testing.T, one, other []byte) {
		var frames Frames
		for _, b := range [][]byte{one, other, one} {
			d, err := Parse(b)
			if (err != nil) != (d.Kind == 0) {
				t.Fatalf("%+v and %v", d, err)
			}
			if got := frames.Add(d); len(got) > MaxFrame {
				t.Fatalf("a frame of %d bytes", len(got))
			}
		}
	})
}
