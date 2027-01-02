// SPDX-License-Identifier: Apache-2.0

package command

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/testing/reference"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
)

func TestReference(t *testing.T) {
	pages, err := program.Reference(commands())
	if err != nil {
		t.Fatal(err)
	}
	for file, text := range pages {
		reference.Matches(t, file, text)
	}
}

// The text of a raw string goes to the terminal as it stands in the source.
func TestHelpIsInPlainLines(t *testing.T) {
	const widest = 130
	var look func(*cobra.Command)
	look = func(cmd *cobra.Command) {
		for line := range strings.Lines(cmd.Short + "\n" + cmd.Long + "\n" + cmd.Example) {
			if line = strings.TrimSuffix(line, "\n"); strings.ContainsRune(line, '\t') || strings.TrimRight(line, " ") != line ||
				len(line) > widest {
				t.Errorf("the help of %s has the line %q", cmd.CommandPath(), line)
			}
		}
		for _, sub := range cmd.Commands() {
			look(sub)
		}
	}
	look(commands())
}

// settings is the names of those that a struct has.
func settings(of reflect.Type, prefix string) (all []string) {
	for f := range of.Fields() {
		name, part := prefix+f.Tag.Get("yaml"), f.Type
		if f.Tag.Get("yaml") == "-" {
			continue // it is for the program that has the network inside
		}
		if part.Kind() == reflect.Pointer {
			part = part.Elem()
		}
		if part.Kind() == reflect.Struct {
			all = append(all, settings(part, name+".")...)
			continue
		}
		all = append(all, name)
	}
	return all
}

// Each setting that a program with networks inside can give has the option that the rule for names gives it, and each option of a
// network is such a setting.
func TestEverySettingIsAnOption(t *testing.T) {
	var shared serveConfig
	ofAll := ethernetCommand()
	ofAll.ResetFlags()
	shared.flags(ofAll)
	shared.checkOption(ofAll) // serve and ethernet have it, and it is of no network
	for kind, c := range map[string]struct {
		cmd      *cobra.Command
		of       reflect.Type
		noOption []string // the names of GPUs, which here are those of the file
		noneSaid []string // which such a program knows by itself
	}{
		site.Ethernet: {cmd: ethernetCommand(), of: reflect.TypeFor[ether.Settings](),
			noOption: []string{"spine"}}, // it is of the pods that a file of networks has
		site.InfiniBand: {cmd: infinibandCommand(), of: reflect.TypeFor[ib.Settings]()},
		site.NVLink: {nvlinkCommand(), reflect.TypeFor[nvlink.Settings](), []string{"gpuPort", "gpuProcessor"},
			[]string{"bmcs"}},
	} {
		want := c.noneSaid
		for _, setting := range settings(c.of, "") {
			if !slices.Contains(c.noOption, setting) {
				want = append(want, optionOf(setting))
			}
		}
		var has []string
		c.cmd.Flags().VisitAll(func(f *pflag.Flag) {
			if ofAll.Flags().Lookup(f.Name) == nil {
				has = append(has, f.Name)
			}
		})
		slices.Sort(want)
		slices.Sort(has)
		if !slices.Equal(has, want) {
			t.Errorf("%s has the options %q, and by its settings %q", kind, has, want)
		}
	}
}
