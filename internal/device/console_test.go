// SPDX-License-Identifier: Apache-2.0

package device

import (
	"slices"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/qemu/child"
)

// What QEMU says of its guest comes after what the guest wrote before it, also where nobody has read that yet.
func TestTheConsoleIsTakenAheadOfAnEvent(t *testing.T) {
	ours, theirs, err := child.Pair()
	if err != nil {
		t.Fatal(err)
	}
	defer ours.Close()
	defer theirs.Close()
	if _, err := theirs.WriteString("before"); err != nil {
		t.Fatal(err)
	}
	rc, err := ours.(syscall.Conn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	s := serial{rc: rc}
	var got []string
	s.settle(func(b []byte) { got = append(got, string(b)) }, func() { got = append(got, "event") })
	if !slices.Equal(got, []string{"before", "event"}) {
		t.Errorf("%q", got)
	}
}
