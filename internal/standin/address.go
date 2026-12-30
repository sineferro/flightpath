// SPDX-License-Identifier: Apache-2.0

package standin

import (
	"net"
	"testing"

	"github.com/sineferro/libhootl/testing/isolate"
)

// FreeUDP is an address of UDP that nobody has.
func FreeUDP(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenPacket("udp4", isolate.Loopback())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().String()
}
