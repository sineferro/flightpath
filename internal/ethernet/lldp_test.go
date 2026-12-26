// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"encoding/hex"
	"strings"
	"testing"
)

// The parts are those of IEEE 802.1AB, clause 8.
func TestAnnouncement(t *testing.T) {
	const want = "0180c200000e" + "024140bf0e85" + "88cc" + // to the nearest bridge, from the switch
		"0207" + "04" + "024140bf0e85" + "0405" + "05" + "73777037" + "0602" + "0078" + // its address, swp7, 120 s
		"080b" + "686f73742d612f65746830" + "0a06" + "6c6561662d31" + // host-a/eth0, leaf-1
		"0c12" + "612073696d756c6174656420737769746368" + "0e04" + "00040004" + "0000" // its text, a bridge, the end
	if got := hex.EncodeToString(announcement(end("leaf-1/swp7"), end("host-a/eth0"))); got != want {
		t.Errorf("it is\n%s\nwant\n%s", got, want)
	}
	long := announcement(end(strings.Repeat("s", 600)+"/"+strings.Repeat("p", 600)), end("a/"+strings.Repeat("e", 600)))
	if n, _, err := readLLDP(long[header:]); err != nil || n.System != strings.Repeat("s", 255) || len(n.Port) != 254 {
		t.Errorf("long names: %+v, %v", n, err)
	}
}

func TestReadLLDP(t *testing.T) {
	const chassis, port, hold = "\x02\x07\x04\x52\x54\x00\x12\x34\x56", "\x04\x03\x03\xab\xcd", "\x06\x02\x01\x00"
	for name, c := range map[string]struct {
		text string
		want Neighbour
		hold int64
	}{
		"the least": {chassis + port + hold + "\x00\x00", Neighbour{Chassis: "52:54:00:12:34:56", Port: "ab:cd"}, 256},
		"other ids, and parts that are not known": {
			"\x02\x03\x07ab\x04\x03\x05p1" + hold + "\xfe\x04\x00\x12\x0f\x01" +
				"\x08\x02po\x0a\x03sys\x00\x00padding",
			Neighbour{Chassis: "ab", Port: "p1", PortDescription: "po", System: "sys"}, 256},
		"a hold time twice":       {text: chassis + port + hold + "\x06\x00" + "\x00\x00"},
		"no end":                  {text: chassis + port + hold},
		"another order":           {text: port + chassis + hold + "\x00\x00"},
		"an end too early":        {text: chassis + port + "\x00\x00"},
		"an id without a text":    {text: chassis + "\x04\x01\x05" + hold + "\x00\x00"},
		"a part that is cut":      {text: chassis + port + hold + "\x0a\x09sys"},
		"a length above 255 too":  {text: chassis + port + hold + "\x0b\x00sys"},
		"nothing":                 {},
		"half of a part's length": {text: chassis + port + hold + "\x0a"},
	} {
		n, hold, err := readLLDP([]byte(c.text))
		if (err == nil) != (c.hold > 0) || err == nil && (n != c.want || hold != c.hold) {
			t.Errorf("%s: %+v for %d s, %v", name, n, hold, err)
		}
	}
}

func FuzzLLDP(f *testing.F) {
	f.Add(announcement(end("leaf-1/swp7"), end("host-a/eth0"))[header:])
	f.Add([]byte("\x02\x02\x04x\x04\x02\x03x\x06\x02\x00\x01\x02\x00\x04\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		n, hold, err := readLLDP(b)
		if err == nil && (hold < 0 || hold > 65535 || len(n.System) > len(b)) || err != nil && hold != 0 {
			t.Errorf("%+v, %d, %v", n, hold, err)
		}
	})
}
