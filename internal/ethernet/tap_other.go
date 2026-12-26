// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package ethernet

import "errors"

func openTap(string) (conn, error) { return nil, errors.New("a tap is for Linux only: use --sockets") }
