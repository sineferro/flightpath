// SPDX-License-Identifier: Apache-2.0

package command

import (
	"github.com/spf13/cobra"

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
	fl.StringVar(&c.UFM.Listen, "ufm-listen", "", "the address of UFM's API for partitions, IP:PORT, none for no API. "+
		"It is of loopback where there is no certificate, as it is in plain text then")
	fl.StringVar(&c.UFM.TokenFile, "ufm-token-file", "", "the file of the token that a client of UFM's API gives")
	fl.StringVar(&c.UFM.Cert, "ufm-cert", "", "the file of the certificate of UFM's API, PEM, with those that lead to its root")
	fl.StringVar(&c.UFM.Key, "ufm-key", "", "the file of the certificate's key, PEM")
	fl.StringVar(&c.UFM.Version, "ufm-version", ib.DefaultUFMVersion, "the version of UFM that its API gives as its own")
	cmd.MarkFlagsRequiredTogether("ufm-listen", "ufm-token-file")
	cmd.MarkFlagsRequiredTogether("ufm-cert", "ufm-key")
}
