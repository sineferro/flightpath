// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/spf13/cobra"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/ib"
)

func infinibandCommand() *cobra.Command {
	return oneCommand(site.InfiniBand, "Run the InfiniBand fabric of a file, with an API that drives it", `
ibsim has the fabric, with its links as the cables and the power are, and OpenSM runs at a port of it while the host of that port
has power. Linux only.

In the line on stdout environment is what has a diagnostic program, as iblinkinfo, see the fabric from OpenSM's port. With
--ufm-listen there is ufm too, the address of UFM's API, which is served while the host of OpenSM's port has power. With
--data-port there is guids, the GUID of each of these ports.`, func(c *serveConfig, cmd *cobra.Command) {
		infinibandOptions(&c.infiniband, cmd, " (required)")
		required(cmd, "ibsim", "umad2sim", "opensm")
	})
}

// infinibandOptions are those of the network alone. Needs is behind those that it cannot do without.
func infinibandOptions(c *ib.Settings, cmd *cobra.Command, needs string) {
	fl := cmd.Flags()
	c.UFM = new(ib.UFMSettings) // until it is seen whether --ufm-listen is there
	fl.StringVar(&c.Manager, "manager", "",
		"the adapter's port that OpenSM is at, enclosure/port (default the first that has a cable)")
	fl.StringVar(&c.Ibsim, "ibsim", "", "the program ibsim"+needs)
	fl.StringVar(&c.Umad2sim, "umad2sim", "", "ibsim's library, libumad2sim.so"+needs)
	fl.StringVar(&c.OpenSM, "opensm", "", "the program opensm"+needs)
	fl.StringVar(&c.RoutingEngine, "routing-engine", ib.DefaultRoutingEngine,
		"OpenSM's option routing_engine, with commas between several")
	fl.BoolVar(&c.QoS, "qos", false, "OpenSM's option qos, which some routing engines need against deadlocks")
	fl.BoolVar(&c.Routes, "routes", false,
		"write the topology and OpenSM's tables into the directory routes of the network, whenever OpenSM has set them")
	fl.StringVar(&c.SAQuery, "saquery", "", "the program saquery, for the service levels with --routes and --qos")
	fl.StringArrayVar(&c.Data.Ports, "data-port", nil, "ENCLOSURE/PORT[=GUID]: an adapter's port that a card of a guest is at, "+
		"and sends data from. Without its GUID it has one that is made of its name")
	fl.StringVar(&c.Data.Listen, "data-listen", "",
		"HOST:PORT: the address, UDP over IPv4, that the cards of --data-port send to")
	cmd.MarkFlagsRequiredTogether("data-port", "data-listen")
	fl.StringArrayVar(&c.Data.Limits, "cable-limit", nil, "RATE, as 30MB/s: how much of the cards' data every cable carries at "+
		"most, in each direction. And ENCLOSURE/PORT=RATE for the cable of one port. It is to compare runs, and flightpath "+
		"measure-limit finds a rate that this computer holds (default as much as the computer can)")
	fl.StringVar(&c.UFM.Listen, "ufm-listen", "", "the address of UFM's API for partitions, IP:PORT, none for no API. "+
		"It is of loopback where there is no certificate, as it is in plain text then")
	fl.StringVar(&c.UFM.TokenFile, "ufm-token-file", "", "the file of the token that a client of UFM's API gives")
	fl.StringVar(&c.UFM.Cert, "ufm-cert", "", "the file of the certificate of UFM's API, PEM, with those that lead to its root")
	fl.StringVar(&c.UFM.Key, "ufm-key", "", "the file of the certificate's key, PEM")
	fl.StringVar(&c.UFM.Version, "ufm-version", ib.DefaultUFMVersion, "the version of UFM that its API gives as its own")
	cmd.MarkFlagsRequiredTogether("ufm-listen", "ufm-token-file")
	cmd.MarkFlagsRequiredTogether("ufm-cert", "ufm-key")
}

func measureLimitCommand() *cobra.Command {
	return measuring(infiniband.Measure)
}

// measuring is the command with what measures.
func measuring(measure func(context.Context, func(int64, fabric.Period)) (int64, error)) *cobra.Command {
	cmd := &cobra.Command{Use: "measure-limit", Short: "Find a limit for cables that this computer holds", Args: cobra.NoArgs,
		Long: `Send data over a small InfiniBand fabric in this process, with every cable full in both directions, at limits from
10MB/s to 500MB/s, and print the highest one that flightpath kept to in three runs of a second each, as --cable-limit takes it. It
stops at the first run that does not count, and stderr has why. So it takes from about a second to half a minute, and needs
neither ibsim nor OpenSM. Linux only.

What a computer holds depends on what else it does. So run this while the guests of your lab run and are as busy as they will be,
or it says too much. It says nothing about a real network.`}
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		rate := func(limit int64) string { return fmt.Sprintf("%dMB/s", limit/1_000_000) }
		best, err := measure(cmd.Context(), func(limit int64, p fabric.Period) {
			fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s\n", rate(limit), strings.Join(append([]string{string(p.Verdict)},
				p.Because...), ": "))
		})
		if err != nil {
			return err
		}
		if best == 0 {
			return exitcode.Findings.Of(errors.New("this computer does not hold even the lowest limit as it is now"))
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), rate(best))
		return err
	}
	return cmd
}
