// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
)

const maxNetworks = 1 << 20 // bytes of a file of networks

// The file of networks says each network by its name, with the settings that a program with networks inside takes, under the
// same keys.
type networksFile struct {
	APIVersion string                  `yaml:"apiVersion"`
	Kind       string                  `yaml:"kind"`
	Pods       fabric.Pods             `yaml:"pods"`
	Networks   map[string]networksKeys `yaml:"networks"`
}

type networksKeys struct {
	File       string          `yaml:"file"`
	Ethernet   *ether.Settings `yaml:"ethernet"`
	Infiniband *ib.Settings    `yaml:"infiniband"`
	NVLink     *nvlinkKeys     `yaml:"nvlink"`
}

// nvlinkKeys has the file of the BMCs too, as the command line has.
type nvlinkKeys struct {
	nvlink.Settings `yaml:",inline"`
	BMCs            string `yaml:"bmcs"`
}

// readNetworks reads a file of networks and the files that it names, in the order of their names.
func readNetworks(path string) (all []wired, pods fabric.Pods, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, exitcode.Usage.Of(err)
	}
	defer f.Close()
	var of networksFile
	head := yamlfile.Head{Version: "flightpath/v0", Kind: "Networks"}
	if err := yamlfile.Read(f, maxNetworks, head, nil, &of); err != nil {
		return nil, nil, exitcode.Usage.Of(yamlfile.At(path, err))
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, nil, err
	}
	broken := func(where, format string, args ...any) error {
		return usage(fmt.Sprintf("%s: %s: ", path, where) + fmt.Sprintf(format, args...))
	}
	if len(of.Networks) == 0 {
		return nil, nil, broken("networks", "there are none")
	}
	for _, name := range slices.Sorted(maps.Keys(of.Networks)) {
		is, where := of.Networks[name], "networks."+name
		if !networkName.MatchString(name) {
			return nil, nil, broken("networks", "%q is not a name of lower-case letters, digits and inner hyphens", name)
		}
		if is.File == "" {
			return nil, nil, broken(where+".file", "the file of the network is to be named")
		}
		w, err := readDesign(network.Path(dir, is.File))
		if err != nil {
			return nil, nil, err
		}
		w.name, w.said, w.dir = name, path+": "+where+"."+w.kind+".", dir
		for kind, there := range map[string]bool{"ethernet": is.Ethernet != nil, "infiniband": is.Infiniband != nil,
			"nvlink": is.NVLink != nil} {
			if there && kind != w.kind {
				return nil, nil, broken(where+"."+kind, "%s is of %s", w.file, w.kind)
			}
		}
		switch {
		case is.Ethernet != nil:
			w.ethernet = *is.Ethernet
		case is.Infiniband != nil:
			w.infiniband = *is.Infiniband
		case is.NVLink != nil:
			w.nvlink = nvlinkConfig{is.NVLink.Settings, network.Path(dir, is.NVLink.BMCs)}
		}
		all = append(all, w)
	}
	if err := namedPods(of.Pods, all); err != nil {
		return nil, nil, broken("pods", "%v", err)
	}
	return all, of.Pods, nil
}

// namedPods refuses a name that is in none of the networks, as it would be passed over.
func namedPods(pods fabric.Pods, all []wired) error {
	there := map[string]bool{}
	for _, w := range all {
		for _, l := range w.links() {
			there[l.A.Enclosure], there[l.B.Enclosure] = true, true
		}
	}
	for _, pod := range slices.Sorted(maps.Keys(pods)) {
		for _, name := range pods[pod] {
			if !there[name] {
				return fmt.Errorf("%s has %q, and no cable of the networks ends there", pod, name)
			}
		}
	}
	return nil
}
