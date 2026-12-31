// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

// Switches tell the manager of every link that comes or goes. One that hangs takes nothing, and must not stop an ibsim that has
// the patches of third-party, and so the fabric. Mended, it brings the links up that came meanwhile.
func TestAHangOnTheRealPrograms(t *testing.T) {
	f, src, _ := realFabric(t)
	ctx := standin.Context(t)
	hang := fabric.Fault{Kind: fabric.ManagerHang}
	if err := f.Fail(ctx, hang); err != nil {
		t.Fatal(err)
	}
	state, _ := src.State()
	for i := range 1500 { // each more than one datagram, and 512 may wait
		links := append([]fabric.Link(nil), state.Links...)
		for j := range links {
			if links[j].A.Enclosure != "d" { // where OpenSM is
				links[j].Up = i%2 == 1
			}
		}
		src.mu.Lock()
		src.state.Links = links
		close(src.changed)
		src.changed = make(chan struct{})
		src.mu.Unlock()
		for range 2 { // the first may be answered before the change is seen
			if _, err := f.Ports(ctx); err != nil {
				t.Fatalf("after %d changes: %v", i, err)
			}
		}
	}
	if err := f.Mend(ctx, hang); err != nil {
		t.Fatal(err)
	}
	for down := true; down; {
		ports, err := f.Ports(ctx)
		if err != nil {
			t.Fatal(err)
		}
		down = false
		for _, p := range ports {
			down = down || p.State != "Active"
		}
	}
}
