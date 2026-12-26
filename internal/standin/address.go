// SPDX-License-Identifier: Apache-2.0

package standin

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"testing"
)

// OwnAddress is one of loopback with any free port, which no other process of the tests uses, where the system has more than
// one. It is for a server that closes its port and takes it again: a test that runs beside this one could get it between.
func OwnAddress() string {
	pid := os.Getpid()
	if runtime.GOOS != "linux" {
		return "127.0.0.1:0"
	}
	return fmt.Sprintf("127.%d.%d.%d:0", 1+pid>>16, pid>>8&0xff, pid&0xff)
}

// FreeUDP is an address of UDP that nobody has.
func FreeUDP(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenPacket("udp4", OwnAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().String()
}
