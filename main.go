// SPDX-License-Identifier: Apache-2.0

// Command flightpath runs the networks between simulated machines, and works out what a network is worth.
package main

import (
	"os"

	"github.com/sineferro/flightpath/internal/command"
)

var stamped string // the version, which the build gives by -X main.stamped=

func main() { os.Exit(command.Main(stamped)) }
