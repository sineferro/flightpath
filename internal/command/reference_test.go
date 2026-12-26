// SPDX-License-Identifier: Apache-2.0

package command

import (
	"reflect"
	"slices"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sineferro/flightpath/internal/reference"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
	"github.com/sineferro/flightpath/program"
)

func TestReference(t *testing.T) {
	pages, err := program.Reference(commands())
	if err != nil {
		t.Fatal(err)
	}
	for file, text := range pages {
		reference.Is(t, file, text)
	}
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
	for kind, c := range map[string]struct {
		cmd      *cobra.Command
		of       reflect.Type
		noOption []string // the names of GPUs, which here are those of the file
		noneSaid []string // which such a program knows by itself
	}{
		site.Ethernet:   {cmd: ethernetCommand(), of: reflect.TypeFor[ether.Settings]()},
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
