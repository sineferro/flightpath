// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"encoding/binary"
	"net"
	"os/exec"
	"syscall"
)

const supported = true

// tether has the kernel kill the program when the thread that starts it ends. A group of its own keeps a Ctrl-C from it, which is
// for flightpath to act on, and has what it starts end with it.
func tether(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}

// countLost has the kernel say with a datagram how many it dropped before, as the socket had no room.
func countLost(c *net.UDPConn) {
	if raw, err := c.SyscallConn(); err == nil {
		raw.Control(func(fd uintptr) { //nolint:errcheck // then nothing is said
			syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RXQ_OVFL, 1) //nolint:errcheck // as above
		})
	}
}

func lostBefore(control []byte) uint32 {
	all, err := syscall.ParseSocketControlMessage(control)
	if err != nil {
		return 0
	}
	for _, m := range all {
		if m.Header.Level == syscall.SOL_SOCKET && m.Header.Type == syscall.SO_RXQ_OVFL && len(m.Data) >= 4 {
			return binary.NativeEndian.Uint32(m.Data)
		}
	}
	return 0
}
