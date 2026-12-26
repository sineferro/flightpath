// SPDX-License-Identifier: Apache-2.0

// Command flightpath runs the networks between simulated machines, and works out what a network is worth.
package main

import (
	"os"

	"github.com/sineferro/flightpath/internal/command"
)

func main() { os.Exit(command.Main()) }
