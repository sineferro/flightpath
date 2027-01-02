// SPDX-License-Identifier: Apache-2.0

package command

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/cli/program"
	"github.com/spf13/cobra"

	"github.com/sineferro/flightpath/internal/ethernet"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/ether"
)

func ethernetCommand() *cobra.Command {
	return oneCommand(site.Ethernet, "Run the Ethernet of a file, with an API that drives it", `
--tap and --sockets say which ports are the hosts', and where the frames of each come from: in host-%n/eth0=sw%n each letter after
a % stands for the same text on both sides. Both may be given, and more than once. The first --tap that names a port counts, then
the first --sockets, --udp and --remote. If none is given each port has a pair of sockets, sockets/HOST-PORT.sw and .vm in the
directory of the network. --uplink is the way out of the network, for one port of a switch that has no cable.

--remote says which ports are on other computers or in other pods, where flightpath ethernet-ports has them and comes to the
address of --remote-listen. One that is not there yet, or no more, is as a host that is off. Who can send to that address can be
any of these hosts: it is for a network that is trusted.

--device has an enclosure of the file, a switch or a host, run in QEMU by a file of kind Device, in place of what the network
would have made of it: swp1 of a switch, and eth0 of a host, is the first card of its ports. With letters as --tap has them one
of it names several. Its disk and its console are in the directory of the network, as devices and console.

In the line on stdout neighbours is the file of what each switch hears by LLDP, and listen the address for the ports on other
computers. It needs no rights.`, func(c *serveConfig, cmd *cobra.Command) {
		ethernetOptions(&c.ethernet, cmd)
		c.checkOption(cmd)
	})
}

// ethernetOptions are those of the network alone.
func ethernetOptions(c *ether.Settings, cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringArrayVar(&c.Taps, "tap", nil, "ENCLOSURE/PORT=NAME: the tap of a host's port. It is there and up. Linux only")
	fl.StringArrayVar(&c.Sockets, "sockets", nil,
		"ENCLOSURE/PORT=PATH: the datagram sockets of a host's port, PATH.sw for this end and PATH.vm for the host's")
	fl.StringArrayVar(&c.UDP, "udp", nil,
		"ENCLOSURE/PORT=HOST:PORT: an address here for a host's port alone, to which QEMU sends frames as they are")
	fl.StringArrayVar(&c.Remote, "remote", nil, "ENCLOSURE/PORT: a host's port that flightpath ethernet-ports has elsewhere")
	fl.StringVar(&c.RemoteListen, "remote-listen", "", "HOST:PORT: the UDP address for the ports of --remote, as :8433")
	cmd.MarkFlagsRequiredTogether("remote", "remote-listen")
	fl.StringVar(&c.Uplink, "uplink", "",
		"SWITCH/PORT=NAME: the tap that a port of a switch leads to, out of the network. Linux only")
	fl.Uint64Var(&c.Seed, "seed", 0, "what the frames that a cable loses are picked by. The same number picks the same")
	fl.StringVar(&c.QEMU, "qemu", "", "the QEMU of the devices, by its path or a name in PATH (default qemu-system-x86_64)")
	fl.Var(devicesFlag{&c.Devices}, "device", "ENCLOSURE=FILE: an enclosure that QEMU runs, as the file of the device says")
}

// devicesFlag adds to the devices of the settings.
type devicesFlag struct{ to *map[string]string }

func (devicesFlag) Type() string   { return "stringArray" }
func (devicesFlag) String() string { return "[]" }

func (f devicesFlag) Set(text string) error {
	enclosure, file, _ := strings.Cut(text, "=")
	if enclosure == "" || file == "" {
		return fmt.Errorf("%q is not ENCLOSURE=FILE", text)
	}
	if _, is := (*f.to)[enclosure]; is {
		return fmt.Errorf("%s is given twice", enclosure)
	}
	if *f.to == nil {
		*f.to = map[string]string{}
	}
	(*f.to)[enclosure] = file
	return nil
}

func (c *serveConfig) checkOption(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&c.check, "check", false,
		"do all that comes before the networks start, print what the devices would be, and start nothing")
}

var letter = regexp.MustCompile("%[a-z]") // of an option, for any text without a slash

// checkPorts refuses an option that names no host's port with a cable, before anything is erased or started.
func (w wired) checkPorts(options []string) error {
	if w.whole != nil { // the options may be of any part
		w.Design = w.whole
	}
	hosts, name := map[string]bool{}, w.PortNames()
	for _, h := range w.Hosts {
		hosts[h.Name] = true
	}
	var cabled []string
	for _, c := range w.Cables {
		if hosts[c.A.Name] {
			cabled = append(cabled, c.A.Name+"/"+name(c.A))
		}
	}
	if len(cabled) == 0 {
		return usage("no host has a cable in " + w.file)
	}
	text := strings.NewReplacer(`*`, `\*`, `?`, `\?`, `[`, `\[`, `\`, `\\`) // as it is in a pattern of package path
	for _, option := range options {
		port, _, _ := strings.Cut(option, "=")
		if !slices.ContainsFunc(cabled, func(name string) bool {
			is, err := path.Match(letter.ReplaceAllString(text.Replace(port), "?*"), name)
			return err == nil && is
		}) {
			return usage(fmt.Sprintf("%s is no host's port that has a cable in %s", port, w.file))
		}
	}
	return nil
}

func ethernetPortsCommand() *cobra.Command {
	var to string
	var taps, sockets []string
	cmd := &cobra.Command{Use: "ethernet-ports", Args: cobra.NoArgs,
		Short: "Carry hosts' ports on this computer to a flightpath ethernet elsewhere, until SIGINT, SIGTERM or SIGHUP",
		Long: `Carry the frames of hosts' ports, which are on taps or sockets of this computer or pod, by UDP to the flightpath
ethernet that has the switches, and back, until SIGINT, SIGTERM or SIGHUP. It needs no rights, and knows nothing of the
cables.

--tap and --sockets are as those of flightpath ethernet, each for one port. The other side names the same ports by --remote.
Either side may start first and come back, also at another address. There is no secrecy and no proof of who sends: the network
between is one that is trusted.

It prints one line of JSON on stdout once it has seen that the taps and sockets are to be had: ports are those that it carries.
A tap or a socket is open while flightpath says that its port has a link, by which a card can see that.`}
	fl := cmd.Flags()
	fl.StringVar(&to, "to", "", "HOST:PORT: what --remote-listen is there. "+
		"A name is looked up again when nothing answers (required)")
	fl.StringArrayVar(&taps, "tap", nil, "ENCLOSURE/PORT=NAME: the tap of a host's port. It is there and up. Linux only")
	fl.StringArrayVar(&sockets, "sockets", nil,
		"ENCLOSURE/PORT=PATH: the datagram sockets of a host's port, PATH.sw for this end and PATH.vm for the host's")
	required(cmd, "to")
	cmd.MarkFlagsOneRequired("tap", "sockets")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		program.OutliveReaders()
		if !ethernet.CanDial(cmd.Context(), to) {
			return usage("--to is HOST:PORT")
		}
		var ports []ethernet.Port
		names := []string{}
		for i, text := range slices.Concat(taps, sockets) {
			at, name, err := ethernet.ParsePort(text)
			if err != nil {
				return usage(err.Error())
			}
			p := ethernet.Port{At: at, Tap: name}
			if i >= len(taps) {
				p = ethernet.Port{At: at, Sockets: name}
			}
			ports, names = append(ports, p), append(names, at.Enclosure+"/"+at.Port)
		}
		c, err := ethernet.NewCarrier(to, ports, slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil)))
		if err != nil {
			return usage(err.Error())
		}
		return stopped.Of(c.Serve(cmd.Context(), func() {
			json.NewEncoder(cmd.OutOrStdout()).Encode(map[string][]string{"ports": names}) //nolint:errcheck // nobody may read
		}))
	}
	return cmd
}
