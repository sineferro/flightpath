// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"log/slog"
	"testing"

	"github.com/sineferro/flightpath/fabric"
)

// A network without devices pays nothing for them, and a frame on its way costs no memory.
func TestAFrameOnItsWayCostsNoMemory(t *testing.T) {
	for _, devs := range []Devices{nil, &devices{names: []string{"host-b"}, dark: map[string]string{}}} {
		costsNoMemory(t, devs)
	}
}

func costsNoMemory(t *testing.T, devs Devices) {
	t.Helper()
	f := New(Config{Taps: patterns(t, "host-%n/eth%c=x"), Devices: devs}, slog.New(slog.DiscardHandler))
	state := fabric.State{Links: cabled("host-a/eth0 leaf-1/swp1", "host-b/eth0 leaf-2/swp1",
		"leaf-1/swp2 spine-1/swp1", "leaf-2/swp2 spine-1/swp2")}
	for _, port := range []string{"host-a/eth0", "host-b/eth0"} {
		f.wires[end(port)] = &wire{out: make(chan []byte, 1), over: make(chan struct{})} // nobody takes what is sent
	}
	if err := f.follow(state); err != nil {
		t.Fatal(err)
	}
	from := f.now.Load().lines[end("host-a/eth0")]
	f.cross(f.now.Load().lines[end("host-b/eth0")], frame("all", "b", "here"), trip{})
	for what, sent := range map[string][]byte{"to a known station": frame("b", "a", "x"), "to all": frame("all", "a", "x")} {
		if n := testing.AllocsPerRun(100, func() { f.cross(from, sent, trip{}) }); n != 0 {
			t.Errorf("%s: %v allocations", what, n)
		}
	}
}
