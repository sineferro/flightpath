// SPDX-License-Identifier: Apache-2.0

package command

import (
	"github.com/sineferro/libhootl/files/secret"
	"github.com/spf13/cobra"

	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/nvlink"
	"github.com/sineferro/flightpath/nmxc/gpuid"
)

// nvlinkConfig has the file of the BMCs too, which in a program with BMCs of its own nobody has to say.
type nvlinkConfig struct {
	nvlink.Settings
	bmcs string
}

// closedBMCs is gpuid.File of a file that is closed to others at each read, as another may take its place.
func closedBMCs(file string, insecure bool) func(enclosure string) (gpuid.BMC, error) {
	read := gpuid.File(file)
	return func(enclosure string) (gpuid.BMC, error) {
		if err := (secret.Files{TakeOpen: insecure}).Check(file); err != nil {
			return gpuid.BMC{}, orInsecure(err)
		}
		return read(enclosure)
	}
}

func nvlinkCommand() *cobra.Command {
	return oneCommand(site.NVLink, "Run the NVLink domain of a file, with an API that drives it", `
The domain is served as NMX-C while its primary switch has power. In the line on stdout nmxc is the address of NMX-C. If the
switch has power then, it listens already.`, func(c *serveConfig, cmd *cobra.Command) { nvlinkOptions(&c.nvlink, cmd) })
}

// nvlinkOptions are those of the network alone.
func nvlinkOptions(c *nvlinkConfig, cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&c.Primary, "primary", "", "the primary switch of the NVLink domain (default the first that has a cable)")
	fl.StringVar(&c.bmcs, "bmcs", "", "the file of the BMCs that tell the GPUs' ids, which nobody else can read. "+
		"Without it they have none, their health is unknown, and no partition can have them")
	fl.StringVar(&c.NMXC.Listen, "nmxc-listen", nvlink.DefaultListen, "the address of NMX-C, IP:PORT. "+
		"It is of loopback where there is no certificate, as it is in plain text then")
	fl.StringVar(&c.NMXC.Cert, "nmxc-cert", "", "the file of the certificate of NMX-C, PEM, with those that lead to its root")
	fl.StringVar(&c.NMXC.Key, "nmxc-key", "", "the file of the certificate's key, PEM")
	fl.StringVar(&c.NMXC.ClientCA, "nmxc-client-ca", "",
		"the file of the CA that signs the clients' certificates, PEM. Without it a client needs none")
	cmd.MarkFlagsRequiredTogether("nmxc-cert", "nmxc-key")
	fl.Uint32Var(&c.MulticastGroups, "multicast-groups", 0,
		"how many multicast groups the partitions may be given in all, 0 for no limit")
}

// parentsBMCs has those that the facts of a parent say.
func parentsBMCs(p *site.Parent) func(enclosure string) (gpuid.BMC, error) {
	return func(enclosure string) (gpuid.BMC, error) {
		b, known := p.BMC(enclosure)
		if !known {
			return gpuid.BMC{}, gpuid.ErrNoBMC
		}
		return gpuid.BMC(b), nil
	}
}
