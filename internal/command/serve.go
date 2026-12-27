// SPDX-License-Identifier: Apache-2.0

package command

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/api"
	"github.com/sineferro/flightpath/internal/credentials"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
	"github.com/sineferro/flightpath/nmxc/gpuid"
	"github.com/sineferro/flightpath/program"
)

type serveConfig struct {
	dir, listen, tokenFile, cert, key, clientCA string
	fresh, insecureFiles                        bool
	given                                       []option // to serve, of kinds that may be in none of its files

	ethernet   ether.Settings
	infiniband ib.Settings
	nvlink     nvlinkConfig
}

// option is one of the command line, with the only kind of network that has it.
type option struct{ name, kind string }

func serveCommand() *cobra.Command {
	var c serveConfig
	cmd := &cobra.Command{Use: "serve FILE...", Short: "Run networks from their files, with an API that drives them",
		Args: cobra.MinimumNArgs(1),
		Long: `Run the network of each file, and serve an operator API that pulls cables, switches power, makes faults, and
saves and restores all of it, until SIGINT, SIGTERM or SIGHUP. The first run has all cables in and power
everywhere, and the next one with the same --dir goes on from what the last one left.

A file is one that flightpath make writes. The network has the name of the file, and its technology says what it is:
"Ethernet 100" and the like are Ethernet, NVLink is NVLink, and all others are InfiniBand. There may be one of each. A
host that is in several files is one host, and a switch has a name that no other file has.

All names are those of the files, as host-1/eth0. What is at the hosts' Ethernet ports is said as in flightpath ethernet.
If nothing is said each has a pair of sockets, sockets/HOST-PORT.sw and .vm in the directory of the network. An option of a kind
that none of the files is of is refused.

It prints one line of JSON on stdout once every network is up: api is the URL of the API, tokenFile the file of its
token, and networks has for each where programs find it, as the status of the API has it. A network that fails
later is down until it is started again by the API, and the others go on.`}
	c.flags(cmd)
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
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		cmd.Flags().Visit(func(f *pflag.Flag) {
			if kind := of[f.Name]; kind != "" {
				c.given = append(c.given, option{f.Name, kind})
			}
		})
		return serveFiles(cmd.Context(), c, "", args, cmd.OutOrStdout(), cmd.ErrOrStderr())
	}
	return cmd
}

// flags has the options that every command that runs networks shares.
func (c *serveConfig) flags(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&c.dir, "dir", "",
		"the directory of the token and of a directory for each network, of one process at a time (required)")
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
func serveFiles(ctx context.Context, c serveConfig, kind string, files []string, stdout, stderr io.Writer) (err error) {
	program.OutliveReaders()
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
				"run a second flightpath for one of them", w.kind))
		}
		all = append(all, w)
	}
	for _, o := range c.given {
		if !slices.ContainsFunc(all, func(w wired) bool { return w.kind == o.kind }) {
			return usage(fmt.Sprintf("--%s is for a network of %s, and no file has one", o.name, o.kind))
		}
	}
	if c.dir == "" {
		return usage("--dir is empty: give the directory by its name, and . for the one that you are in")
	}
	if err := apart(all); err != nil {
		return err
	}
	links, ports := wire(all)
	cables, err := fabric.NewCables(links)
	if err != nil {
		return program.Usage.Of(err)
	}
	if c.clientCA != "" && c.cert == "" {
		return usage("--client-ca is for --cert")
	}
	if err := c.refuseOpen("key", c.key); err != nil {
		return err
	}
	certificates, err := credentials.KeyPair(c.cert, c.key)
	if err != nil {
		return refused(err)
	}
	known, err := credentials.Clients(c.clientCA)
	if err != nil {
		return refused(err)
	}
	l, address, err := listenAPI(ctx, c.listen, certificates == nil)
	if err != nil {
		return err
	}
	defer l.Close()
	if c.dir, err = filepath.Abs(c.dir); err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return program.Usage.Of(err)
	}
	dir, err := c.enter()
	if err != nil {
		return err
	}
	defer dir.Close()
	if c.tokenFile == "" {
		c.tokenFile = filepath.Join(c.dir, "token")
	}
	if c.tokenFile, err = filepath.Abs(c.tokenFile); err != nil {
		return err
	}
	if c.fresh {
		if err := c.erase(ctx, all, cables); err != nil {
			return err
		}
	}
	was, err := c.resume(cables)
	if err != nil {
		return err
	}
	token, err := ownToken(c.tokenFile, c.insecureFiles)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	members := []site.Member{}
	defer func() { err = errors.Join(err, closeAll(members)) }()
	for _, w := range all {
		m, err := c.member(ctx, w, network.Site{Source: cables, Log: log.With("network", w.name)})
		if err != nil {
			return err
		}
		members = append(members, m)
	}
	if err := startAll(ctx, members); err != nil || ctx.Err() != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := site.New(ctx, site.Config{Cables: cables, HasPort: func(e fabric.End) bool { return ports[e] }, Networks: members,
		Keep: c.kept(), From: was, Log: log})
	defer func() { cancel(); err = errors.Join(err, s.Wait()) }()
	line := struct {
		API       string             `json:"api"`
		TokenFile string             `json:"tokenFile"`
		Networks  map[string]site.At `json:"networks"`
	}{address, c.tokenFile, map[string]site.At{}}
	switch {
	case certificates != nil:
		line.API = "https://" + address
	case !strings.HasPrefix(address, socketScheme):
		line.API = "http://" + address
	}
	var names []string
	assumed := map[string][]string{}
	for i, w := range all {
		names, assumed[w.kind] = append(names, w.name), standIns[w.kind]
		line.Networks[w.name] = members[i].At()
	}
	json.NewEncoder(stdout).Encode(line) //nolint:errcheck // it serves on without a reader
	served := make(chan error, 1)
	go func() {
		served <- api.Serve(ctx, l, api.Config{Name: strings.Join(names, "+"), Site: s, StandIns: assumed, Token: token,
			Certificates: certificates, Clients: known, Log: log})
	}()
	select {
	case err = <-served:
	case <-s.Done():
		cancel()
		err = <-served
	}
	return err
}

func (c *serveConfig) kept() string { return filepath.Join(c.dir, "kept.json") }

// enter has the directory for this process alone until dir is closed.
func (c *serveConfig) enter() (*os.File, error) {
	dir, err := os.Open(c.dir)
	if err != nil {
		return nil, program.Usage.Of(err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil { //nolint:gosec // it is small
		dir.Close()
		return nil, program.Usagef("another process has the directory %s: stop it, or give another directory", c.dir)
	}
	return dir, nil
}

// resume has what the last run left, for the cables too.
func (c *serveConfig) resume(cables *fabric.Cables) (*site.Kept, error) {
	was, err := site.Resume(c.kept(), cables)
	if errors.Is(err, site.ErrKept) || errors.Is(err, site.ErrKeptOther) {
		err = fmt.Errorf("%w: %s. --fresh begins anew", err, c.kept())
	}
	return was, program.Usage.Of(err)
}

const minToken = 16

// ownToken reads the token of an API of this program's, or makes one where the file is not there.
func ownToken(file string, insecure bool) (string, error) {
	token, err := credentials.Token(file, insecure)
	if errors.Is(err, fs.ErrNotExist) {
		if err := makeToken(file); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", program.Usage.Of(err)
		}
		token, err = credentials.Token(file, insecure) // that of another process, if it was first
	}
	if err != nil {
		return "", refused(err)
	}
	if len(token) < minToken {
		return "", program.Usagef("a token has at least %d characters, and that in %s has not", minToken, file)
	}
	return token, nil
}

// makeToken has the file there with all its text or not at all, and leaves one that is there already.
func makeToken(file string) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".token-") // of mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(rand.Text() + "\n")
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Link(f.Name(), file)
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
var singular = map[string]string{"taps": "tap", "data.ports": "data-port", "data.limits": "cable-limit"}

// optionOf is the option for a setting of a network: with a dash for each dot, and one before each capital.
func optionOf(setting string) string {
	setting = cmp.Or(singular[setting], setting)
	return strings.ToLower(capital.ReplaceAllString(strings.ReplaceAll(setting, ".", "-"), "$1-$2"))
}

// wrong is an error of the settings of a network, by the option that has it.
func wrong(err error) error {
	if of, is := errors.AsType[*network.SettingError](err); is {
		err = fmt.Errorf("--%s: %w", optionOf(of.Setting), of.Err)
	}
	return refused(err)
}

// refused gives an error of what the command line says its code.
func refused(err error) error {
	if errors.Is(err, credentials.ErrOpen) {
		return program.Refused.Of(orInsecure(err))
	}
	return program.Usage.Of(err)
}

// orInsecure says of a file that is open how to have it taken all the same.
func orInsecure(err error) error {
	if errors.Is(err, credentials.ErrOpen) {
		return fmt.Errorf("%w, or give --insecure-files", err)
	}
	return err
}

// refuseOpen is for the file of a secret, by the option that names it. What else is wrong with one, or that there is none, is for
// who reads it to tell.
func (c *serveConfig) refuseOpen(option, file string) error {
	if err := credentials.Closed(file, c.insecureFiles); errors.Is(err, credentials.ErrOpen) {
		return refused(fmt.Errorf("--%s: %w", option, err))
	}
	return nil
}

// member makes the network of a file.
func (c *serveConfig) member(ctx context.Context, w wired, in network.Site) (site.Member, error) {
	m := site.Member{Name: w.name, Kind: w.kind}
	dir := filepath.Join(c.dir, w.name)
	switch w.kind {
	case site.Ethernet:
		settings := c.ethernet
		ports := slices.Concat(settings.Taps, settings.Sockets, settings.UDP, settings.Remote)
		if len(ports) == 0 {
			own, err := w.ownSockets(dir)
			if err != nil {
				return m, err
			}
			settings.Sockets = own
		}
		config, err := settings.Config("")
		if err != nil {
			return m, wrong(err)
		}
		if err := w.checkPorts(ports); err != nil {
			return m, err
		}
		config.Dir = dir
		n, err := ether.New(in, config)
		if err != nil {
			return m, program.Usage.Of(err)
		}
		m.Network, m.Settle = n.Network, n.Settle
		m.At = func() site.At { return site.At{Neighbours: n.Neighbours(), Listen: n.Listen()} }
	case site.InfiniBand:
		settings := c.infiniband
		if settings.UFM.Listen == "" {
			if settings.UFM.Cert != "" {
				return m, usage("--ufm-cert is for --ufm-listen")
			}
			settings.UFM = nil
		} else if err := c.refuseOpen("ufm-key", settings.UFM.Key); err != nil {
			return m, err
		} else {
			settings.UFM.InsecureFiles = c.insecureFiles
		}
		if err := ib.CheckTechnology(w.Technology); err != nil {
			return m, program.Usagef("the network %s: %w", w.name, err)
		}
		config, err := settings.Config("")
		if err != nil {
			return m, wrong(err)
		}
		config.Dir, config.Speed = dir, w.Technology
		n, err := ib.Open(ctx, in, config)
		if err != nil {
			return m, program.Usage.Of(err)
		}
		m.Network, m.Settle, m.Period = n.Network, n.Settle, n.Period
		m.At = func() site.At { return site.At{Environment: n.Environment(), UFM: n.UFM(), GUIDs: n.GUIDs()} }
	default:
		if err := cmp.Or(c.refuseOpen("nmxc-key", c.nvlink.NMXC.Key), c.refuseOpen("bmcs", c.nvlink.bmcs)); err != nil {
			return m, err
		}
		config, err := c.nvlink.Config("")
		if err != nil {
			return m, wrong(err)
		}
		config.Dir, config.Name, config.Version = dir, name, program.Version()
		if config.BMC = closedBMCs(c.nvlink.bmcs, c.insecureFiles); c.nvlink.bmcs == "" {
			config.BMC = func(string) (gpuid.BMC, error) { return gpuid.BMC{}, gpuid.ErrNoBMC }
		}
		n, err := nvlink.Open(ctx, in, config)
		if err != nil {
			return m, program.Usage.Of(err)
		}
		// NMX-C reads the cables at each call, so there is nothing to wait for.
		m.Network = n.Network
		m.At = func() site.At { return site.At{NMXC: n.NMXC()} }
	}
	return m, nil
}
