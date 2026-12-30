// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package infiniband

import "net"

const supported = false

func countLost(*net.UDPConn) {}

func lostBefore([]byte) uint32 { return 0 }
