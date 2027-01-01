// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/graph"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/topology/cabling"
)

// wired is a network of a file.
type wired struct {
	file, name, kind string
	*cabling.Design
	ofNetwork
	dir  string // that relative paths in the settings are of, "" for that of the process
	said string // what is before the key of a setting, "" where the settings are options
	// Of a network that is split, where Design is this part with the far ends of its trunks:
	whole *cabling.Design
	split *ether.Split
	parts fabric.Parts
}

// ofNetwork are the settings of one network, of which only those of its kind count.
type ofNetwork struct {
	ethernet   ether.Settings
	infiniband ib.Settings
	nvlink     nvlinkConfig
}

// kinds is that of each family.
var kinds = map[string]string{cabling.Ethernet: site.Ethernet, cabling.InfiniBand: site.InfiniBand, cabling.NVLink: site.NVLink}

// readNetwork reads the file of a network, which has its name from the file.
func readNetwork(path string) (w wired, err error) {
	if w, err = readDesign(path); err != nil {
		return w, err
	}
	base := filepath.Base(path)
	if ext := filepath.Ext(base); ext != "" && ext != ".yaml" {
		return w, usage(fmt.Sprintf("the file of a network ends in .yaml, and what is before that is its name: %s", path))
	}
	if w.name = strings.TrimSuffix(base, ".yaml"); !networkName.MatchString(w.name) {
		return w, usage(fmt.Sprintf(
			"a network has its name from its file, of lower-case letters, digits and inner hyphens: %s", path))
	}
	return w, nil
}

// readDesign reads the file of a network, and gives it no name.
func readDesign(path string) (w wired, err error) {
	f, err := os.Open(path)
	if err != nil {
		return w, exitcode.Usage.Of(err)
	}
	defer f.Close()
	family := ""
	if w.Design, err = cabling.Read(f); err == nil {
		family, err = cabling.Family(w.Technology)
	}
	if err != nil {
		return w, exitcode.Usage.Of(yamlfile.At(path, err))
	}
	w.file, w.kind = path, kinds[family]
	return w, nil
}

// apart refuses a switch that has the name of another of the files, and a port that has a cable in two of them. A host may be in
// several.
func apart(all []wired) error {
	type box struct {
		file     string
		isSwitch bool
	}
	seen := map[string]box{}
	for _, w := range all {
		for _, h := range w.Hosts {
			if was, is := seen[h.Name]; is && was.isSwitch {
				return usage(fmt.Sprintf("%s has the switch %s, and %s a host of that name: change one of the two", was.file,
					h.Name, w.file))
			}
			seen[h.Name] = box{w.file, false}
		}
		for _, s := range w.Switches {
			if was, is := seen[s.Name]; is && was.isSwitch {
				return usage(fmt.Sprintf("%s and %s each have a switch %s: change one of the two", was.file, w.file, s.Name))
			} else if is {
				return usage(fmt.Sprintf("%s has the switch %s, and %s a host of that name: change one of the two", w.file,
					s.Name, was.file))
			}
			seen[s.Name] = box{w.file, true}
		}
	}
	return oneCable(all)
}

// oneCable refuses a port that has a cable in two networks.
func oneCable(all []wired) error {
	type plug struct{ network, peer string }
	cabled := map[fabric.End]plug{}
	for _, w := range all {
		for _, l := range w.links() {
			for _, end := range [2][2]fabric.End{{l.A, l.B}, {l.B, l.A}} {
				port, peer := end[0], end[1].Enclosure+"/"+end[1].Port
				if was, is := cabled[port]; is {
					from := port.Enclosure + "/" + port.Port
					return usage(fmt.Sprintf("%s has a cable from %s to %s, and %s one from %s to %s: a port has one cable",
						was.network, from, was.peer, w.name, from, peer))
				}
				cabled[port] = plug{w.name, peer}
			}
		}
	}
	return nil
}

// end is the end of a cable of the file by the names of its ports.
func (w wired) end() func(cabling.End) fabric.End {
	name := w.PortNames()
	return func(e cabling.End) fabric.End { return fabric.End{Enclosure: e.Name, Port: name(e)} }
}

// links are the cables of the file.
func (w wired) links() (all []fabric.Link) {
	end := w.end()
	for _, c := range w.Cables {
		all = append(all, fabric.Link{A: end(c.A), B: end(c.B), Up: true})
	}
	return all
}

// source is the cables of the network alone, among those of all.
func (w wired) source(cables *fabric.Cables) fabric.Source {
	own := map[fabric.End]bool{}
	for _, l := range w.links() {
		own[l.A] = true
	}
	switches := map[string]bool{}
	for _, s := range w.Switches {
		switches[s.Name] = !w.foreign(s.Name)
	}
	of := fabric.Portion{Cable: func(l fabric.Link) bool { return own[l.A] },
		Port: func(e fabric.End) bool { return switches[e.Enclosure] }, Follows: w.kind == site.Ethernet}
	if w.split != nil {
		of.Stays = func(l fabric.Link) bool { return w.parts[l.A.Enclosure] != w.parts[l.B.Enclosure] }
	}
	return cables.Part(of)
}

// wire has every cable of the networks, and every port, by the names that they have in the files. A host of one name is one host
// in all networks. The far end of a trunk takes no plug but that of the cable which only has for it, by its A.
func wire(all []wired) (links []fabric.Link, ports map[fabric.End]bool, only map[fabric.End]fabric.End) {
	ports, only = map[fabric.End]bool{}, map[fabric.End]fabric.End{}
	for _, w := range all {
		end := w.end()
		for _, s := range w.Switches {
			for p := range s.Ports {
				if w.foreign(s.Name) {
					break // it has only the ports of its trunks
				}
				ports[end(cabling.End{Name: s.Name, Port: p + 1})] = true
			}
		}
		for _, h := range w.Hosts {
			for p := range w.Adapters {
				ports[end(cabling.End{Name: h.Name, Port: p + 1})] = true
			}
		}
		for _, l := range w.links() {
			links = append(links, l)
			ports[l.A], ports[l.B] = true, true
			if w.foreign(l.A.Enclosure) {
				only[l.A] = fabric.End{} // its own plug is never moved
			}
			if w.foreign(l.B.Enclosure) {
				only[l.B] = l.A
			}
		}
	}
	return links, ports, only
}

// design is what the files say beside their cables, for questions about them.
func design(all []wired, ports map[fabric.End]bool) graph.Design {
	d := graph.Design{Ports: slices.Collect(maps.Keys(ports)), Network: map[string]string{}}
	for _, w := range all {
		for _, s := range w.Switches {
			d.Switches = append(d.Switches, s.Name)
		}
		name := w.PortNames()
		for _, c := range w.Cables {
			d.Network[c.A.Name+"/"+name(c.A)] = w.name
		}
	}
	return d
}
