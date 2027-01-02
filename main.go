// SPDX-License-Identifier: Apache-2.0

// Command flightpath runs the networks between simulated machines, and works out what a network is worth.
package main

import (
	"os"

	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/process/group"
	"github.com/sineferro/libhootl/process/watch"

	"github.com/sineferro/flightpath/internal/command"
)

var stamped string // the version, which the build gives by -X main.stamped=

func main() {
	group.Reaper() // before all else: outside Linux it is what ends the QEMU of a flightpath that was killed
	// With FLIGHTPATH_TELL set, a second process tells that URL how this one ended.
	os.Exit(watch.Run("flightpath", stamped, func() (int, error) { return command.Main(stamped), program.Failure() }))
}
