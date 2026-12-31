// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/wholefile"
	"github.com/spf13/cobra"

	"github.com/sineferro/flightpath/topology/cabling"
)

var networkName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func makeCommand() *cobra.Command {
	var ask cabling.Ask
	var roost, technology, blocking string
	var lanes int
	cmd := &cobra.Command{Use: "make NAME", Short: "Make a network with every cable from a few parameters",
		Long: `Plan a network with few switches that carries what is asked, and write it with every cable by its ports.
It starts nothing. The ports have the names of the technology, and NAME is before the name of each switch, as compute-leaf-1/p1,
so that networks can run beside each other.

A fat-tree of two tiers has the fewest switches. One of three has as many hosts on a leaf as it takes, and fewer can need fewer
switches: with --rails, try --group.

The file goes to networks/NAME.yaml of a roost, or to stdout without one. It is for people to read and to change, and
flightpath serve runs it. A file that is there is never written over. stderr has what was made, with figures that are worked out
from the cables.`,
		Args: cobra.ExactArgs(1)}
	fl := cmd.Flags()
	fl.StringVar(&roost, "roost", "", "the roost to write to")
	fl.IntVar(&ask.Hosts, "hosts", 0, "how many hosts (required)")
	fl.IntVar(&ask.Rails, "rails", 0, "the adapters of a host, each on a rail of its own")
	fl.IntVar(&ask.Adapters, "adapters", 0, "the adapters of a host, where they have no rails (default 1)")
	fl.IntVar(&ask.Radix, "radix", 64, "the ports of a switch")
	fl.StringVar(&ask.Shape, "shape", cabling.FatTree, "fat-tree, dragonfly, or dragonfly+ with leaves and spines in its groups")
	fl.StringVar(&blocking, "blocking", "", "the blocking factor at most, as 2:1 (default 1:1, or a balanced dragonfly)")
	fl.IntVar(&ask.Planes, "planes", 1, "how many planes, each with switches of its own and a port of every adapter")
	fl.IntVar(&ask.OnLeaf, "rails-on-leaf", 1, "how many rails share a leaf")
	fl.IntVar(&ask.Group, "group", 0, "how many hosts share leaves, or as many as a leaf takes if that is less "+
		"(default what needs the fewest\n"+
		"switches in two tiers, and as many as a leaf takes in three)")
	fl.StringVar(&technology, "technology", "NDR", `that of a lane, as HDR, NDR, XDR, NVLink or "Ethernet 100"`)
	fl.IntVar(&lanes, "lanes", 0, "the lanes of each cable (default 1 for Ethernet, and 4 for the others)")
	required(cmd, "hosts")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		endAtOnce()
		if !networkName.MatchString(args[0]) {
			return usage("a name is of lower-case letters, digits and inner hyphens")
		}
		family, err := cabling.Family(technology)
		if err != nil {
			return usage(fmt.Sprintf("--technology %q is not known: it is as HDR, NDR, XDR, NVLink or \"Ethernet 100\"",
				technology))
		}
		if !cmd.Flags().Changed("lanes") {
			if lanes = 4; family == cabling.Ethernet {
				lanes = 1
			}
		}
		if lanes < 1 {
			return usage(fmt.Sprintf("--lanes is 1 or more, and not %d", lanes))
		}
		var ok bool
		if ask.Blocking, ok = cabling.ReadRatio(blocking); !ok && blocking != "" {
			return usage("--blocking is a ratio as 2:1")
		}
		ask.Name = args[0]
		d, err := cabling.Make(ask)
		if errors.Is(err, cabling.ErrAsk) {
			return usage(err.Error())
		} else if err != nil {
			return err
		}
		d.Technology, d.Lanes = technology, lanes
		worth, err := d.Worth()
		if err != nil {
			return err
		}
		said := fmt.Sprintf("%s: %s\n%s", args[0], size(d), figures(worth))
		var text bytes.Buffer
		if err := d.Write(&text, "Made by flightpath make. "+said); err != nil {
			return usage(err.Error())
		}
		if roost == "" {
			_, err = text.WriteTo(cmd.OutOrStdout())
		} else {
			err = writeNew(roost, "networks", args[0]+".yaml", &text)
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.ErrOrStderr(), said)
		return err
	}
	return cmd
}

// size counts what a network has.
func size(d *cabling.Design) string {
	var levels []string
	words := []string{"leaves", "spines", "cores"}
	if tiers := d.Switches[len(d.Switches)-1].Level; tiers == 1 && d.Shape == cabling.Classic {
		words[0] = "routers"
	}
	for level, word := range words {
		n := 0
		for _, s := range d.Switches {
			if s.Level == level+1 {
				n++
			}
		}
		if n > 0 {
			levels = append(levels, fmt.Sprintf("%d %s", n, word))
		}
	}
	return fmt.Sprintf("%d hosts with %d ports each, %d switches (%s), %d cables", len(d.Hosts), len(d.Adapters), len(d.Switches),
		strings.Join(levels, ", "), len(d.Cables))
}

func figures(w cabling.Worth) string {
	blocking, through := "none, as no switch is above another", "none, with one port"
	if w.Blocking != nil {
		blocking = cabling.Ratio(w.Blocking)
	}
	if w.Global != nil {
		blocking += " in a group, " + cabling.Ratio(w.Global) + " between groups"
	}
	if exact, is := w.Throughput.Exact(); w.Throughput.High != nil && is {
		through = exact.RatString()
	} else if w.Throughput.High != nil {
		through = "at most " + w.Throughput.High.RatString()
		if w.Throughput.Low != nil {
			through = "at least " + w.Throughput.Low.RatString() + ", " + through
		}
	}
	return "blocking factor " + blocking + "; worst-case throughput " + through
}

// writeNew writes a file of a roost that is not there yet, whole or not at all.
func writeNew(roost, kind, name string, text io.Reader) error {
	r, err := os.OpenRoot(roost)
	if err != nil {
		return exitcode.Usage.Of(err)
	}
	defer r.Close()
	if _, err := r.Stat("roost.yaml"); err != nil {
		return exitcode.Usage.Of(fmt.Errorf("%s is no roost: %w", roost, err))
	}
	if err := r.Mkdir(kind, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return exitcode.Usage.Of(err)
	}
	began := false
	err = wholefile.NewIn(r, kind+"/"+name, func(f *os.File) error {
		began = true
		_, err := io.Copy(f, text)
		return errors.Join(err, f.Chmod(0o644)) // it holds no secret
	})
	switch {
	case errors.Is(err, os.ErrExist):
		return exitcode.Refused.Of(fmt.Errorf("the file exists: %s", filepath.Join(roost, kind, name)))
	case !began:
		return exitcode.Usage.Of(err)
	}
	return err
}
