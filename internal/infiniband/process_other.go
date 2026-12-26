// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package infiniband

import (
	"net"
	"os/exec"
	"syscall"
)

const supported = false

func tether(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func countLost(*net.UDPConn) {}

func lostBefore([]byte) uint32 { return 0 }
