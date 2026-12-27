// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
)

const guid = 0x02abcdfffe000101

// datagram has a size and what its header says, and zeros.
func datagram(size, words int, lane, next byte) []byte {
	b := make([]byte, size)
	if size >= lrh {
		copy(b, []byte{0x12, 0x34, lane, next, 0x56, 0x78, byte(words >> 8), byte(words)})
	}
	return b
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		name          string
		b             []byte
		payload, size int // where it begins, and its size. 0 for a datagram that is refused
	}{
		{"without a GRH", datagram(88, 20, 0, 2), 20, 56},
		{"with a GRH", datagram(128, 30, 0, 3), 60, 56},
		{"nothing after the transport's header", datagram(32, 6, 0, 2), 20, 0},
		{"a service level and a lane", datagram(88, 20, 0xf0, 0xf2), 20, 56},
		{"reserved bits of the length", datagram(88, 0xf800|20, 0, 2), 20, 56},
		{"the longest", datagram(MaxSize, 2047, 0, 2), 20, 8164},
		{"empty", nil, 0, 0},
		{"a footer and less than a header", datagram(12, 1, 0, 2), 0, 0},
		{"more than it says", datagram(88, 19, 0, 2), 0, 0},
		{"less than it says", datagram(88, 21, 0, 2), 0, 0},
		{"IPv6 alone", datagram(88, 20, 0, 1), 0, 0},
		{"a part of the GRH", datagram(56, 12, 0, 3), 0, 0},
		{"a part of the transport's header", datagram(24, 4, 0, 2), 0, 0},
		{"no ICRC", datagram(28, 5, 0, 2), 0, 0},
		{"no command", datagram(20, 3, 0, 0), 0, 0},
		{"a command that is none", binary.BigEndian.AppendUint64(append(datagram(12, 3, 0, 0)[:8], 0, 0, 0, 8), guid), 0, 0},
		{"a command that goes on",
			binary.BigEndian.AppendUint64(append(datagram(12, 4, 0, 0)[:8], 0, 0, 0, 1, 0, 0, 0, 0), guid), 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.payload == 0 {
				if p, err := Parse(c.b); !errors.Is(err, ErrPacket) {
					t.Fatalf("it is %+v, %v", p, err)
				}
				return
			}
			at := c.payload - bth
			copy(c.b[at+2:], []byte{0x80, 0x05, 0xff, 0x00, 0x01, 0x02})
			binary.BigEndian.PutUint64(c.b[len(c.b)-footer:], guid)
			p, err := Parse(c.b)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Payload) != c.size || c.size > 0 && &p.Payload[0] != &c.b[c.payload] {
				t.Errorf("the payload has %d bytes, or is elsewhere", len(p.Payload))
			}
			p.Payload = nil
			want := Packet{Port: guid, DLID: 0x1234, SLID: 0x5678, Words: (len(c.b) - footer) / 4, Key: 0x8005, Pair: 0x102}
			if p.Port != want.Port || p.DLID != want.DLID || p.SLID != want.SLID || p.Words != want.Words || p.Key != want.Key ||
				p.Pair != want.Pair || p.Command != 0 {
				t.Errorf("it is %+v, want %+v", p, want)
			}
		})
	}
}

// The other side of the format has the same file.
func TestDatagramsThatBothSidesHave(t *testing.T) {
	file, err := os.ReadFile("testdata/datagrams.txt")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for record := range strings.SplitSeq(string(file), "\n\n") {
		var name, is, digits string
		for line := range strings.Lines(record) {
			key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
			switch key {
			case "name":
				name = value
			case "is":
				is = value
			case "hex":
				digits += value
			}
		}
		if name == "" {
			continue // the comment at the top
		}
		b, err := hex.DecodeString(digits)
		if err != nil {
			t.Fatal(name, err)
		}
		kind, _, _ := strings.Cut(is, " ")
		kinds[kind]++
		p, err := Parse(b)
		got, again := "", b
		mad, _ := p.MAD()
		switch {
		case errors.Is(err, ErrVersion):
			got = "another version"
		case err != nil:
			got = "none"
		case p.Command >= Waits:
			got = fmt.Sprintf("command %x bytes %016x guid %016x", uint32(p.Command), p.Bytes, p.Port)
			again = Count(p.Command, p.Bytes, p.Port)
		case p.Command != 0:
			got = fmt.Sprintf("command %x guid %016x", uint32(p.Command), p.Port)
			again = Link(p.Command, p.Port)
		default:
			got = fmt.Sprintf("packet to %04x from %04x key %04x pair %06x guid %016x", p.DLID, p.SLID, p.Key, p.Pair, p.Port)
			if mad != nil {
				again = Management(p.DLID, p.SLID, p.Pair, mad, p.Port)
			}
		}
		if got != is {
			t.Errorf("%s: it is %q, want %q", name, got, is)
		}
		if !bytes.Equal(again, b) {
			t.Errorf("%s: it is written as\n%x, want\n%x", name, again, b)
		}
	}
	if want := map[string]int{"command": 8, "packet": 5, "another": 2, "none": 8}; !maps.Equal(kinds, want) {
		t.Errorf("the file has %v, want %v", kinds, want)
	}
}

func TestLink(t *testing.T) {
	want := []byte{0xff, 0xff, 0, 0, 0xff, 0xff, 0, 3, 0, 0, 0, 5, 0x02, 0xab, 0xcd, 0xff, 0xfe, 0, 1, 1}
	if got := Link(Shutdown, guid); !bytes.Equal(got, want) {
		t.Errorf("it is %x, want %x", got, want)
	}
	for c := Connect; c <= Shutdown; c++ {
		if p, err := Parse(Link(c, guid)); err != nil || p.Command != c || p.Port != guid {
			t.Errorf("command %d is %+v, %v", c, p, err)
		}
	}
}

func TestManagement(t *testing.T) {
	mad := []byte(strings.Repeat("mad!", MADSize/4))
	for pair, lane := range map[uint32]byte{0: 0xf0, 1: 0} {
		b := Management(7, 9, pair, mad, guid)
		p, err := Parse(b)
		if err != nil || p.DLID != 7 || p.SLID != 9 || p.Pair != pair || p.Key != 0xffff || p.Port != guid || p.Command != 0 {
			t.Fatalf("it is %+v, %v", p, err)
		}
		if got, from := p.MAD(); !bytes.Equal(got, mad) || from != pair {
			t.Errorf("the datagram is %q, from %d", got, from)
		}
		if b[2] != lane || b[lrh] != 0x64 {
			t.Errorf("the lane is %x, and the opcode %x", b[2], b[lrh])
		}
		// Queue pair 1 has a Q_Key that everybody knows.
		if key := binary.BigEndian.Uint32(b[20:]); pair == 1 && key != 0x80010000 {
			t.Errorf("the Q_Key is %x", key)
		}
	}
	for _, p := range []Packet{{Pair: 2, Payload: make([]byte, 264)}, {Pair: 1, Payload: make([]byte, 260)}, {}} {
		if mad, _ := p.MAD(); mad != nil {
			t.Errorf("%d bytes to %d are a management datagram", len(p.Payload), p.Pair)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(Link(Connect, guid))
	f.Add(Count(Credit, NoLimit, guid))
	f.Add(Management(1, 2, 1, make([]byte, MADSize), guid))
	f.Add(datagram(128, 30, 0, 3))
	f.Add(datagram(56, 12, 0, 3))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Parse(b)
		if err != nil {
			return
		}
		if 4*p.Words+footer != len(b) || len(p.Payload) > len(b) || (p.Command != 0) != (p.Payload == nil) {
			t.Errorf("%x is %+v", b, p)
		}
		if p.Command >= Waits && !bytes.Equal(Count(p.Command, p.Bytes, p.Port)[lrh:], b[lrh:]) {
			t.Errorf("%x is %+v, which is written as something else", b, p)
		}
		if mad, _ := p.MAD(); mad != nil && len(mad) != MADSize {
			t.Errorf("a management datagram has %d bytes", len(mad))
		}
	})
}
