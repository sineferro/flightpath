// SPDX-License-Identifier: Apache-2.0

// Package command is the command line of flightpath. It runs the networks between simulated machines, from their files:
// Ethernet, InfiniBand, simulated by ibsim and OpenSM and served as a part of UFM's API, and NVLink, served as NMX-C.
package command

import (
	"errors"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/process/watch"
	"github.com/spf13/cobra"
)

const name = "flightpath"

// stopped is the code of a network that did not come up, or that ended by itself.
const stopped exitcode.Code = 10

var whileServing = []program.Exit{{Code: exitcode.Done, Text: "stopped by a signal"},
	{Code: exitcode.Usage, Text: "usage error: " +
		"a bad flag, file or address, or a network without what a flag names"},
	{Code: exitcode.Refused, Text: "refused: the file of a token, a key or the BMCs is open to its group or others"}}

var aNetwork = program.Exit{Code: stopped, Text: "a network did not come up, or what serves it ended by itself"}

// Main runs the command line of this process, and returns the code to exit with. stamp is the version that the build gave, or "".
func Main(stamp string) int { return program.Main(commands(), stamp) }

func usage(text string) error { return exitcode.Usage.Of(errors.New(text)) }

func commands() *cobra.Command {
	root := program.New(name, "Networks of simulated machines",
		`Flightpath runs the networks between simulated machines, and works out what a network is worth.

serve runs networks from their files, with an API that pulls cables, switches power and makes faults. ethernet, infiniband and
nvlink do the same for one network of that kind, with the options of that kind alone. ethernet-ports carries the Ethernet of
hosts on another computer to it. measure-limit finds how much cables may carry here at most. make writes the file of a network,
and report says what one is worth and what is cabled wrong.

`+watch.Help(name),
		program.Exits(ethernetCommand(), append(whileServing, aNetwork)...),
		program.Exits(infinibandCommand(), append(whileServing, aNetwork)...),
		program.Exits(nvlinkCommand(), append(whileServing, aNetwork)...),
		program.Exits(ethernetPortsCommand(), whileServing[0], aNetwork),
		program.Exits(makeCommand(), program.Exit{Code: exitcode.Usage, Text: "usage error: a bad flag, or no such network"},
			program.Exit{Code: exitcode.Refused, Text: "refused: the roost has a network of the name"}),
		program.Exits(measureLimitCommand(), program.Exit{Code: exitcode.Findings, Text: "it holds not even the lowest limit"}),
		program.Exits(reportCommand(),
			program.Exit{Code: exitcode.Done,
				Text: "the network is as intended, within its tolerance, or somebody has accepted it"},
			program.Exit{Code: exitcode.Findings, Text: "it is not, or it cannot be told"},
			program.Exit{Code: exitcode.Usage, Text: "usage error: a bad flag, or a file that is not there or is broken"}),
		program.Exits(serveCommand(), append(whileServing, aNetwork)...))
	root.PersistentPreRunE = program.NoneEmpty
	return root
}

func required(cmd *cobra.Command, flags ...string) {
	for _, name := range flags {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
}
