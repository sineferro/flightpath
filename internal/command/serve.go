// SPDX-License-Identifier: Apache-2.0

package command

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	apidriven "github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/dirlock"
	"github.com/sineferro/libhootl/files/secret"
	"github.com/sineferro/libhootl/process/watch"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/api"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
)

type serveConfig struct {
	dir, listen, tokenFile, cert, key, clientCA string
	part                                        string // of networks that are split, "" for whole ones
	fresh, insecureFiles, driven, graphql       bool
	check                                       bool
	plans                                       []ether.Plan // of the Ethernets that were made
	noParentAfter                               time.Duration
	given                                       []option     // to serve, of kinds that may be in none of its files
	ofNetwork                                                // those of the options
	parent                                      *site.Parent // nil for a run that is free
}

// option is one of the command line, with the only kind of network that has it.
type option struct{ name, kind string }

func serveCommand() *cobra.Command {
	var c serveConfig
	var networks string
	cmd := &cobra.Command{Use: "serve {FILE... | --networks FILE}",
		Short: "Run networks from their files, with an API that drives them",
		Args: func(cmd *cobra.Command, args []string) error {
			switch {
			case networks == "":
				return cobra.MinimumNArgs(1)(cmd, args)
			case len(args) > 0:
				return errors.New("--networks has the files of the networks: give none beside it")
			}
			return nil
		},
		Long: `Run the network of each file, and serve an operator API that pulls cables, switches power, makes faults, and
saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. The first run has all cables in and power
everywhere, and the next one with the same --dir goes on from what the last one left.

A file is one that flightpath make writes. The network has the name of the file, and its technology says what it is:
"Ethernet 100" and the like are Ethernet, NVLink is NVLink, and all others are InfiniBand. There may be one of each. A
host that is in several files is one host, a port has one cable in all of them, and a switch has a name that no other
file has.

For several networks of a kind give a file of networks by --networks instead, and no options of a kind. It names each
network, with its file and its settings, which have the names of the keys that parliament takes:

  apiVersion: flightpath/v0
  kind: Networks
  networks:
    mgmt: {file: mgmt.yaml}
    storage: {file: storage.yaml, ethernet: {uplink: storage-leaf-1/swp9=tap0, seed: 7}}

The key of an option is its name without what is said of its kind, as ufm.listen for --ufm-listen. Lists are of several, as
sockets and data.ports, and bmcs is under nvlink. A relative path is of the directory of the file.

A site whose file has pods can run in several processes, each with the same files and one --part: the name of a pod, which has
the switches that the file names and their hosts, or spine for what is in no pod. Each Ethernet needs remoteListen, the UDP
address of the spine's process, and spine, by which the pods reach it. Without --part all of it runs here.

  pods: {p1: [leaf-1, leaf-2], p2: [leaf-3, leaf-4]}

All names are those of the files, as host-1/eth0. What is at the hosts' Ethernet ports is said as in flightpath ethernet.
If nothing is said each has a pair of sockets, sockets/HOST-PORT.sw and .vm in the directory of the network. An option of a kind
that none of the files is of is refused.

It prints one line of JSON on stdout once every network is up: api is the URL of the API, tokenFile the file of its
token, and networks has for each where programs find it, as the status of the API has it. A network that fails
later is down until it is started again by the API, and the others go on.`}
	c.flags(cmd)
	cmd.Flags().StringVar(&networks, "networks", "",
		"a file that names the networks, with the file and the settings of each, instead of FILE")
	cmd.Flags().StringVar(&c.part, "part", "",
		"run one part of the networks of --networks: a pod by its name there, or spine for what is in no pod")
	of := map[string]string{} // the kind of an option, "" for one of all networks
	added := func(kind string) {
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			if _, is := of[f.Name]; !is {
				of[f.Name] = kind
			}
		})
	}
	added("")
	ethernetOptions(&c.ethernet, cmd)
	added(site.Ethernet)
	infinibandOptions(&c.infiniband, cmd, " (required for InfiniBand)")
	added(site.InfiniBand)
	nvlinkOptions(&c.nvlink, cmd)
	added(site.NVLink)
	c.checkOption(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		cmd.Flags().Visit(func(f *pflag.Flag) {
			if kind := of[f.Name]; kind != "" {
				c.given = append(c.given, option{f.Name, kind})
			}
		})
		if networks == "" && cmd.Flags().Changed("part") {
			return usage("--part is of the pods that a file of --networks has")
		}
		if networks == "" {
			return serveFiles(cmd.Context(), c, "", args, cmd.OutOrStdout(), cmd.ErrOrStderr())
		}
		if len(c.given) > 0 {
			return usage(fmt.Sprintf("--%s is of one network: say it under its name in the file of --networks", c.given[0].name))
		}
		all, pods, err := readNetworks(networks)
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("part") {
			if err := apart(all); err != nil { // of other parts too
				return err
			}
			if all, err = partOf(all, pods, c.part); err != nil {
				return err
			}
		}
		return serveNetworks(cmd.Context(), c, all, cmd.OutOrStdout(), cmd.ErrOrStderr())
	}
	return cmd
}

// flags has the options that every command that runs networks shares.
func (c *serveConfig) flags(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&c.dir, "dir", "",
		"the directory of the token and of a directory for each network, of one process at a time (required)")
	fl.BoolVar(&c.graphql, "graphql", true, "answer questions in GraphQL about what hangs on what")
	fl.BoolVar(&c.fresh, "fresh", false,
		"begin anew: all cables in, power everywhere and no partitions. It erases what flightpath wrote "+
			"in the directories of these networks, and no other file")
	fl.StringVar(&c.listen, "listen", "127.0.0.1:0",
		"the address of the operator API: IP:PORT, or unix:/path for a socket of mode 0600. "+
			"Without a certificate IP is of loopback, as the API is in plain text then")
	fl.StringVar(&c.tokenFile, "token-file", "",
		"the file of the operator API's token, mode 0600, which is made if it is not there (default token in --dir)")
	fl.StringVar(&c.cert, "cert", "", "the file of the certificate of the operator API, PEM, with those that lead to its root")
	fl.StringVar(&c.key, "key", "", "the file of the certificate's key, PEM")
	fl.StringVar(&c.clientCA, "client-ca", "",
		"the file of the CA that signs the clients' certificates, PEM. Without it a client needs none")
	fl.BoolVar(&c.insecureFiles, "insecure-files", false,
		"take the files of tokens, keys and the BMCs even if their group or others can read or write them")
	fl.BoolVar(&c.driven, "driven", false,
		"a parent sets the facts, by facts/set of the API, and the acts on cables and power are refused")
	fl.DurationVar(&c.noParentAfter, "no-parent-after", 10*time.Second,
		"with --driven: how long the parent may be silent before the status has no-parent")
	required(cmd, "dir")
	cmd.MarkFlagsRequiredTogether("cert", "key")
}

// oneCommand is serve for one network of a kind, with the options of that kind.
func oneCommand(kind, short, about string, options func(*serveConfig, *cobra.Command)) *cobra.Command {
	var c serveConfig
	cmd := &cobra.Command{Use: kind + " FILE", Short: short, Args: cobra.ExactArgs(1),
		Long: `Run the network of a file, one that flightpath make writes or one of yours, and serve an operator API that pulls
cables, switches power, makes faults, and saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. It does what
flightpath serve does, and that runs several networks at once.
` + about}
	c.flags(cmd)
	options(&c, cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return serveFiles(cmd.Context(), c, kind, args, cmd.OutOrStdout(), cmd.ErrOrStderr())
	}
	return cmd
}

// standIns is what is assumed of each kind, in words that docs/stand-ins.md explains.
var standIns = map[string][]string{
	site.Ethernet:   {"no-cable-speed", "power-at-once", "ways-at-once"},
	site.InfiniBand: {"dark-node-keeps-lids", "guids-of-names", "width-4x"},
	site.NVLink:     {"power-at-once", "primary-told"},
}

// serveFiles runs the networks of the files, which are all of the kind where that is not "".
func serveFiles(ctx context.Context, c serveConfig, kind string, files []string, stdout, stderr io.Writer) error {
	var all []wired
	for _, path := range files {
		w, err := readNetwork(path)
		if err != nil {
			return err
		}
		if kind != "" && w.kind != kind {
			return usage(fmt.Sprintf("the network of %s is of %s: run flightpath %s, or flightpath serve", path, w.kind, w.kind))
		}
		if slices.ContainsFunc(all, func(o wired) bool { return o.kind == w.kind || o.name == w.name }) {
			return usage(fmt.Sprintf("two networks have one name, or are both of %s: "+
				"name several of a kind in a file of --networks", w.kind))
		}
		w.ofNetwork = c.ofNetwork
		all = append(all, w)
	}
	for _, o := range c.given {
		if !slices.ContainsFunc(all, func(w wired) bool { return w.kind == o.kind }) {
			return usage(fmt.Sprintf("--%s is for a network of %s, and no file has one", o.name, o.kind))
		}
	}
	return serveNetworks(ctx, c, all, stdout, stderr)
}

func serveNetworks(ctx context.Context, c serveConfig, all []wired, stdout, stderr io.Writer) (err error) {
	program.OutliveReaders()
	if c.dir == "" {
		return usage("--dir is empty: give the directory by its name, and . for the one that you are in")
	}
	if c.driven && c.noParentAfter <= 0 {
		return usage("--no-parent-after is the time that a parent may be silent, and is more than none")
	}
	if err := apart(all); err != nil {
		return err
	}
	links, ports, only := wire(all)
	cables, err := fabric.NewCables(links)
	if err != nil {
		return exitcode.Usage.Of(err)
	}
	if c.dir, err = filepath.Abs(c.dir); err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return exitcode.Usage.Of(err)
	}
	dir, err := c.enter()
	if err != nil {
		return err
	}
	defer dir.Close()
	if c.tokenFile, err = filepath.Abs(cmp.Or(c.tokenFile, filepath.Join(c.dir, "token"))); err != nil {
		return err
	}
	for _, w := range all {
		if filepath.Join(c.dir, w.name) == c.tokenFile {
			return usage(fmt.Sprintf("the network %s would have its directory where the API's token is, %s: "+
				"give its file another name, or --token-file", w.name, c.tokenFile))
		}
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	// Before a network starts, so that whatever is wrong is told then, and no other program has the address meanwhile.
	server, err := endpoint.Open(endpoint.Config{Address: c.listen, TokenFile: c.tokenFile,
		Cert: c.cert, Key: c.key, ClientCA: c.clientCA, InsecureFiles: c.insecureFiles, Profiles: watch.Profiles(), Log: log})
	if err != nil {
		return orInsecure(err)
	}
	defer server.Close()
	if c.fresh && !c.check {
		if err := c.erase(ctx, all, cables); err != nil {
			return err
		}
	}
	var was *site.Kept
	if !c.fresh || !c.check { // what --fresh would erase is not looked at
		if was, err = c.resume(cables); err != nil {
			return err
		}
	}
	if c.driven {
		c.parent = site.NewParent(clock.Real(), c.noParentAfter)
	}
	members := []site.Member{}
	defer func() { err = errors.Join(err, closeAll(members)) }()
	for _, w := range all {
		in := network.Site{Source: w.source(cables), Log: log.With("network", w.name)}
		var m site.Member
		if c.parent != nil {
			in.Clock = answered{c.parent.Time}
		}
		m, err = c.member(ctx, w, in)
		if err != nil {
			return err
		}
		members = append(members, m)
	}
	if err := c.together(ports); err != nil {
		return err
	}
	if c.check {
		for _, p := range c.plans {
			for _, line := range p.Lines {
				fmt.Fprintln(stdout, line) //nolint:errcheck // nobody may read
			}
		}
		return nil
	}
	if err := startAll(ctx, members); err != nil || ctx.Err() != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := site.New(ctx, site.Config{Cables: cables, HasPort: hasPort(ports, only), Networks: members,
		Keep: c.kept(), From: was, Log: log,
		Parent: c.parent, Clock: timeOf(c.parent)})
	defer func() { cancel(); err = errors.Join(err, s.Wait()) }()
	line := struct {
		endpoint.Ready
		Networks map[string]site.At `json:"networks"`
	}{server.Ready(), map[string]site.At{}}
	var names []string
	assumed := map[string][]string{}
	for i, w := range all {
		names, assumed[w.kind] = append(names, w.name), standIns[w.kind]
		if slices.ContainsFunc(members, func(m site.Member) bool { return m.Kind == w.kind && len(m.Devices) > 0 }) {
			assumed[w.kind] = append(slices.Clone(standIns[w.kind]), "device-ports-unseen")
		}
		line.Networks[w.name] = members[i].At()
	}
	json.NewEncoder(stdout).Encode(line) //nolint:errcheck // it serves on without a reader
	served := make(chan error, 1)
	go func() {
		served <- api.Serve(ctx, server, api.Config{Name: strings.Join(names, "+"), Site: s, Part: c.part, StandIns: assumed,
			Log: log, Design: design(all, ports), NoGraphQL: !c.graphql})
	}()
	select {
	case err = <-served:
	case <-s.Done():
		cancel()
		err = <-served
	}
	return err
}

// together holds the devices of all Ethernets to the limits of one program, and takes from ports those of a device for which
// it has no card.
func (c *serveConfig) together(ports map[fabric.End]bool) error {
	devices, memory, computer := 0, int64(0), int64(0)
	for _, p := range c.plans {
		devices, memory, computer = devices+len(p.Cards), memory+p.Memory, max(computer, p.Computer)
		maps.DeleteFunc(ports, func(e fabric.End, _ bool) bool { return p.NoCard(e) })
	}
	switch {
	case devices > ether.MaxDevices:
		return usage(fmt.Sprintf("%d devices, and %d are the most", devices, ether.MaxDevices))
	case computer > 0 && memory > computer:
		return usage(fmt.Sprintf("the devices have %d MiB of memory, and this computer has %d", memory>>20, computer>>20))
	}
	return nil
}

func hasPort(ports map[fabric.End]bool, only map[fabric.End]fabric.End) func(cable, to fabric.End) bool {
	return func(cable, to fabric.End) bool {
		of, is := only[to]
		return ports[to] && (!is || of == cable)
	}
}

func (c *serveConfig) kept() string { return filepath.Join(c.dir, "kept.json") }

// enter has the directory for this process alone until dir is closed.
func (c *serveConfig) enter() (*dirlock.Held, error) {
	dir, err := dirlock.Lock(c.dir)
	if errors.Is(err, dirlock.ErrHeld) {
		err = fmt.Errorf("another process has the directory %s: stop it, or give another directory", c.dir)
	}
	return dir, exitcode.Usage.Of(err)
}

// resume has what the last run left, for the cables too.
func (c *serveConfig) resume(cables *fabric.Cables) (*site.Kept, error) {
	was, err := site.Resume(c.kept(), cables)
	if errors.Is(err, site.ErrKept) || errors.Is(err, site.ErrKeptOther) {
		err = fmt.Errorf("%w: %s. --fresh begins anew", err, c.kept())
	}
	return was, exitcode.Usage.Of(err)
}

// startAll is over once every network is up, or with the error of one that failed.
func startAll(ctx context.Context, members []site.Member) error {
	for _, m := range members {
		if err := m.Start(); err != nil {
			return stopped.Of(err)
		}
	}
	// Each is looked at once more after the last is up, as it may have failed since.
	for _, m := range slices.Concat(members, members) {
		for {
			is, changed := m.Status()
			if is.Phase == network.Up {
				break
			} else if is.Phase == network.Failed {
				return stopped.Of(fmt.Errorf("the network %s: %w", m.Name, is.Err))
			}
			select {
			case <-changed:
			case <-ctx.Done():
				return nil
			}
		}
	}
	return nil
}

func closeAll(members []site.Member) (err error) {
	// It is over in a moment, unless a panic left something that nobody can end.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, m := range members {
		err = errors.Join(err, m.Close(ctx))
	}
	return err
}

// capital is where a word of a setting's name begins, as the CA of clientCA.
var capital = regexp.MustCompile(`([a-z])([A-Z])`)

// singular has the option of a setting that is a list, where its name is of several. One of --sockets is of two sockets.
var singular = map[string]string{"taps": "tap", "devices": "device", "data.ports": "data-port", "data.limits": "cable-limit"}

// optionOf is the option for a setting of a network: with a dash for each dot, and one before each capital.
func optionOf(setting string) string {
	setting = cmp.Or(singular[setting], setting)
	return strings.ToLower(capital.ReplaceAllString(strings.ReplaceAll(setting, ".", "-"), "$1-$2"))
}

// wrong is an error of the settings of the network, by the option or the key that has it.
func (w wired) wrong(err error) error {
	if of, is := errors.AsType[*network.SettingError](err); is {
		err = fmt.Errorf("%s: %w", w.named(of.Setting), of.Err)
	}
	return refused(err)
}

// named is a setting of the network as whoever gave it knows it.
func (w wired) named(setting string) string {
	if w.said == "" {
		return "--" + optionOf(setting)
	}
	return w.said + setting
}

// refused gives an error of what the command line says its code.
func refused(err error) error {
	if errors.Is(err, secret.ErrOpen) {
		return exitcode.Refused.Of(orInsecure(err))
	}
	return exitcode.Usage.Of(err)
}

// orInsecure says of a file that is open how to have it taken all the same.
func orInsecure(err error) error {
	if errors.Is(err, secret.ErrOpen) {
		return fmt.Errorf("%w, or give --insecure-files", err)
	}
	return err
}

// refuseOpen is for the file of a secret, by what names it. What else is wrong with one, or that there is none, is for
// who reads it to tell.
func (c *serveConfig) refuseOpen(named, file string) error {
	if err := (secret.Files{TakeOpen: c.insecureFiles}).Check(file); errors.Is(err, secret.ErrOpen) {
		return refused(fmt.Errorf("%s: %w", named, err))
	}
	return nil
}

// member makes the network of a file.
func (c *serveConfig) member(ctx context.Context, w wired, in network.Site) (site.Member, error) {
	m := site.Member{Name: w.name, Kind: w.kind}
	dir := filepath.Join(c.dir, w.name)
	switch w.kind {
	case site.Ethernet:
		settings := w.ethernet
		ports := slices.Concat(settings.Taps, settings.Sockets, settings.UDP, settings.Remote)
		config, err := settings.Config(w.dir)
		if err != nil {
			return m, w.wrong(err)
		}
		if err := w.checkPorts(ports); err != nil {
			return m, err
		}
		config.Dir, config.Split = dir, w.split
		n, err := ether.New(in, config)
		if err != nil {
			return m, w.wrong(err)
		}
		c.plans = append(c.plans, n.Plan())
		m.Devices = slices.Sorted(maps.Keys(n.Plan().Cards))
		m.Network, m.Settle = n.Network, n.Settle
		m.At = func() site.At {
			return site.At{Ethernet: &site.AtEthernet{Listen: n.Listen(), Neighbours: n.Neighbours()}}
		}
	case site.InfiniBand:
		settings := w.infiniband
		// The options are there without a value, and a key of a file is not there or asks for the API.
		if w.said == "" && settings.UFM != nil && settings.UFM.Listen == "" {
			if settings.UFM.Cert != "" {
				return m, usage("--ufm-cert is for --ufm-listen")
			}
			settings.UFM = nil
		}
		if settings.UFM != nil {
			ufm := *settings.UFM
			ufm.InsecureFiles, settings.UFM = c.insecureFiles, &ufm
		}
		if err := ib.CheckTechnology(w.Technology); err != nil {
			return m, exitcode.Usagef("the network %s: %w", w.name, err)
		}
		config, err := settings.Config(w.dir)
		if err != nil {
			return m, w.wrong(err)
		}
		config.Dir, config.Speed = dir, w.Technology
		n, err := ib.Open(ctx, in, config)
		if err != nil {
			return m, exitcode.Usage.Of(err)
		}
		m.Network, m.Settle, m.Period = n.Network, n.Settle, n.Period
		m.At = func() site.At {
			return site.At{InfiniBand: &site.AtInfiniBand{Environment: n.Environment(), GUIDs: n.GUIDs(), UFM: n.UFM()}}
		}
	default:
		if err := c.refuseOpen(w.named("bmcs"), w.nvlink.bmcs); err != nil {
			return m, err
		}
		settings := w.nvlink.Settings
		settings.NMXC.InsecureFiles = c.insecureFiles
		config, err := settings.Config(w.dir)
		if err != nil {
			return m, w.wrong(err)
		}
		config.Dir, config.Name, config.Version = dir, name, program.Version()
		switch {
		case w.nvlink.bmcs != "":
			config.BMC = closedBMCs(w.nvlink.bmcs, c.insecureFiles)
		case c.parent != nil:
			config.BMC = parentsBMCs(c.parent)
		}
		n, err := nvlink.Open(ctx, in, config)
		if err != nil {
			return m, exitcode.Usage.Of(err)
		}
		// NMX-C reads the cables at each call, so there is nothing to wait for.
		m.Network = n.Network
		m.At = func() site.At { return site.At{NVLink: &site.AtNVLink{NMXC: n.NMXC()}} }
	}
	return m, nil
}

// answered is the clock of a parent, whose other scales the API refuses for what cannot follow them.
type answered struct{ *apidriven.Clock }

func (answered) AnswersForScale() {}

// timeOf is the time of a site: nil, for the real one, without a parent.
func timeOf(p *site.Parent) fabric.Clock {
	if p == nil {
		return nil
	}
	return p.Time
}
