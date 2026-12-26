// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"
)

var (
	adapterPorts = func(e fabric.End) bool { return cabledAdapter.MatchString(e.Port) }
	switchPorts  = cabledSwitchPort
)

// cabled is a site with these cables, each as "a b", or "a b down".
func cabled(cables ...string) []fabric.Link {
	var links []fabric.Link
	for _, c := range cables {
		words := strings.Fields(c)
		end := func(text string) fabric.End {
			enclosure, port, _ := strings.Cut(text, "/")
			return fabric.End{Enclosure: enclosure, Port: port}
		}
		l := fabric.Link{A: end(words[0]), B: end(words[1]), Up: len(words) == 2 || words[2] != "down"}
		if l.Up && len(words) > 2 {
			l.To = end(words[2])
		}
		links = append(links, l)
	}
	return links
}

func TestTopology(t *testing.T) {
	long := strings.Repeat("x", 80)
	links := cabled(
		"spine/p2 core/p1", // before what leads to it
		"tray-1/gpu0-nvlink0 nvswitch/p1",
		"tray-1/hca0 leaf/p1 down",
		"nvswitch/p2 nvspine/p1",
		"leaf/p10 spine/p1",
		"leaf/p2 "+long+"/hca1",
		"leaf/mgmt0 office/p1",
		"tray-1/mgmt0 office/p2",
	)
	top, err := newTopology(links, adapterPorts, switchPorts)
	if err != nil {
		t.Fatal(err)
	}
	const want = `switchguids=0x02f0dd190c13c400
Switch	2 "S-02f0dd190c13c400"		# "spine" base port 0 lid 0 lmc 0
[1]	"S-LEAF"[10]		# lid 0 4xHDR
[2]	"S-CORE"[1]		# lid 0 4xHDR

switchguids=0xCORE
Switch	1 "S-CORE"		# "core" base port 0 lid 0 lmc 0
[1]	"S-02f0dd190c13c400"[2]		# lid 0 4xHDR

caguids=0xTRAY
Ca	1 "H-TRAY"		# "tray-1/hca0"
[1]	"S-LEAF"[1]		# lid 0 4xHDR

switchguids=0xLEAF
Switch	10 "S-LEAF"		# "leaf" base port 0 lid 0 lmc 0
[1]	"H-TRAY"[1]		# lid 0 4xHDR
[2]	"H-LONG"[1]		# lid 0 4xHDR
[10]	"S-02f0dd190c13c400"[1]		# lid 0 4xHDR

caguids=0xLONG
Ca	1 "H-LONG"		# "CUT"
[1]	"S-LEAF"[2]		# lid 0 4xHDR

`
	hex := func(name string) string { return fmt.Sprintf("%016x", guid(name)) }
	filled := strings.NewReplacer("LEAF", hex("leaf"), "CORE", hex("core"), "TRAY", hex("tray-1/hca0"), "LONG", hex(long+"/hca1"),
		"CUT", long[:63]).Replace(want)
	if got := string(top.file("HDR")); got != filled {
		t.Errorf("got\n%s\nwant\n%s", got, filled)
	}
}

func TestTopologyOfAdaptersAlone(t *testing.T) {
	top, err := newTopology(cabled("a/hca0 b/hca0"), adapterPorts, switchPorts)
	if err != nil || len(top.nodes) != 2 || top.nodes[0].isSwitch || top.nodes[1].isSwitch {
		t.Error(top, err)
	}
}

// star is a switch of so many adapters.
func star(name string, adapters int) (cables []string) {
	for i := range adapters {
		cables = append(cables, fmt.Sprintf("%s-%d/hca0 %s/p%d", name, i, name, i+1))
	}
	return cables
}

func TestTopologyLimits(t *testing.T) {
	stars := func(switches, adapters int) (cables []string) {
		for i := range switches {
			cables = append(cables, star(fmt.Sprintf("s%d", i), adapters)...)
		}
		return cables
	}
	for _, c := range []struct {
		name   string
		cables []string
		says   string
	}{
		{"nodes", stars(128, 15), ""},
		{"one node more", append(stars(128, 15), "s0/p16 more/hca0"), "2049 nodes"},
		{"switches", stars(256, 1), ""},
		{"one switch more", stars(257, 1), "257 switches"},
		// 128 switches with a port 0 and 95 more, and 1024 adapters: 13312 ports.
		{"ports", highest(128, 8, 95), ""},
		{"one port more", append(highest(128, 8, 95), "s0/p96 more/hca0"), "13314 ports"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := newTopology(cabled(c.cables...), adapterPorts, switchPorts)
			if (err == nil) != (c.says == "") || err != nil && !strings.Contains(err.Error(), c.says) {
				t.Error(err)
			}
		})
	}
}

// highest is switches with a few adapters, of which one is at a high port.
func highest(switches, adapters, port int) (cables []string) {
	for i := range switches {
		name := fmt.Sprintf("s%d", i)
		cables = append(cables, star(name, adapters-1)...)
		cables = append(cables, fmt.Sprintf("%s-last/hca0 %s/p%d", name, name, port))
	}
	return cables
}

func TestTopologyRefuses(t *testing.T) {
	for _, c := range []struct {
		name, cables, says string
	}{
		{"no adapter", "tray/gpu0 sw/p1", "no cable"},
		{"a port of neither", "tray/hca0 leaf/mgmt0", "leaf/mgmt0"},
		{"a port of neither at the far end", "tray/hca0 leaf/p1,leaf/p2 tray-2/eth0", "tray-2/eth0"},
		{"port 0", "tray/hca0 leaf/p0", "leaf/p0"},
		{"port 255", "tray/hca0 leaf/p255", "leaf/p255"},
		{"a number twice", "tray/hca0 leaf/p1,tray/hca1 leaf/p01", "p1 and p01"},
		{"a switch with an adapter", "tray/hca0 leaf/p1,leaf/hca0 spine/p1", "leaf/hca0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := newTopology(cabled(strings.Split(c.cables, ",")...), adapterPorts, switchPorts)
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Error(err)
			}
		})
	}
}
