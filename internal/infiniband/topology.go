// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
)

const (
	// What ibsim has room for, by constants of its source. A switch is a node too, and its own port 0 is a port.
	maxNodes    = 2048
	maxSwitches = 256
	maxPorts    = 256*36 + 2048*2

	maxPort        = 254 // of a switch, by the architecture
	maxDescription = 63  // of a node, in ibsim
)

var (
	errNoCables = errors.New("no cable of the site ends at a port of an InfiniBand adapter")
	errChanged  = errors.New("the site has other cables than at the start")
)

// topology is the InfiniBand part of a site's cables, whether they are in or out.
type topology struct {
	links  []fabric.Link // all of the site, as first read
	nodes  []*node
	cables []cable
}

// node is one of ibsim's: a switch, or an adapter's port, which is an adapter of its own there.
type node struct {
	name     string
	guid     uint64 // an adapter's port has the next one
	isSwitch bool
	ports    map[int]port // by number: what each is cabled to
	names    map[int]string
}

type port struct {
	*node
	number int
}

// cable is link number link of the site.
type cable struct {
	link int
	a, b port
}

// newTopology takes the cables of adapters' ports, those of the switches that they lead to, and so on.
func newTopology(links []fabric.Link, isAdapter func(fabric.End) bool,
	switchPort func(fabric.End) (int, bool)) (*topology, error) {
	t := &topology{links: links}
	in, switches := make([]bool, len(links)), map[string]bool{}
	ofSwitch := func(e fabric.End) bool { _, is := switchPort(e); return is && switches[e.Enclosure] }
	take := func(i int) {
		in[i] = true
		for _, e := range []fabric.End{links[i].A, links[i].B} {
			if !isAdapter(e) {
				switches[e.Enclosure] = true
			}
		}
	}
	for i, l := range links {
		if isAdapter(l.A) || isAdapter(l.B) {
			take(i)
		}
	}
	for before := -1; before != len(switches); {
		before = len(switches)
		for i, l := range links {
			if !in[i] && (ofSwitch(l.A) || ofSwitch(l.B)) {
				take(i)
			}
		}
	}

	nodes := map[string]*node{}
	for i, l := range links {
		if !in[i] {
			continue
		}
		c := cable{link: i}
		for _, end := range []struct {
			fabric.End
			at *port
		}{{l.A, &c.a}, {l.B, &c.b}} {
			name, number := end.Enclosure+"/"+end.Port, 1
			if isAdapter(end.End) {
				if switches[end.Enclosure] {
					return nil, fmt.Errorf("%s is an adapter's port in an enclosure that is a switch", name)
				}
			} else {
				var err error
				if number, err = switchNumber(switchPort, end.End); err != nil {
					return nil, err
				}
				name = end.Enclosure
			}
			n := nodes[name]
			if n == nil {
				n = &node{name: name, guid: guid(name), isSwitch: !isAdapter(end.End),
					ports: map[int]port{}, names: map[int]string{}}
				nodes[name] = n
				t.nodes = append(t.nodes, n)
			}
			if other, taken := n.names[number]; taken {
				return nil, fmt.Errorf("%s has two ports with the number %d, %s and %s", end.Enclosure, number, other, end.Port)
			}
			n.names[number] = end.Port
			*end.at = port{n, number}
		}
		c.a.ports[c.a.number], c.b.ports[c.b.number] = c.b, c.a
		t.cables = append(t.cables, c)
	}
	return t, t.check()
}

func switchNumber(switchPort func(fabric.End) (int, bool), e fabric.End) (int, error) {
	number, is := switchPort(e)
	if !is {
		return 0, fmt.Errorf("%s/%s has an InfiniBand cable, and is neither an adapter's port nor a switch's by its name",
			e.Enclosure, e.Port)
	}
	if number < 1 || number > maxPort {
		return 0, fmt.Errorf("%s/%s: the ports of an InfiniBand switch are numbered from 1 to %d", e.Enclosure, e.Port, maxPort)
	}
	return number, nil
}

func (t *topology) check() error {
	if len(t.cables) == 0 {
		return errNoCables
	}
	switches, ports := 0, 0
	for _, n := range t.nodes {
		if n.isSwitch {
			switches++
			ports++
		}
		ports += n.size()
	}
	for _, l := range []struct {
		what      string
		has, most int
	}{
		{"nodes, switches and adapters' ports together,", len(t.nodes), maxNodes},
		{"switches", switches, maxSwitches},
		{"ports, with port 0 of each switch,", ports, maxPorts},
	} {
		if l.has > l.most {
			return fmt.Errorf("the fabric has %d %s and ibsim holds at most %d", l.has, l.what, l.most)
		}
	}
	return nil
}

// find is the cable of an adapter's port.
func (t *topology) find(e fabric.End) (cable, bool) {
	i := slices.IndexFunc(t.cables, func(c cable) bool {
		return t.links[c.link].A == e && !c.a.isSwitch || t.links[c.link].B == e && !c.b.isSwitch
	})
	if i < 0 {
		return cable{}, false
	}
	return t.cables[i], true
}

// first is the first adapter's port that has a cable.
func (t *topology) first() fabric.End {
	for _, c := range t.cables {
		if !c.a.isSwitch {
			return t.links[c.link].A
		} else if !c.b.isSwitch {
			return t.links[c.link].B
		}
	}
	return fabric.End{}
}

// adapter is the node of an adapter's port, which has a cable.
func (t *topology) adapter(e fabric.End) *node {
	c, _ := t.find(e)
	if t.links[c.link].A == e {
		return c.a.node
	}
	return c.b.node
}

// reached is the adapters' ports that have a way to a node by the links that are up, by number.
func (t *topology) reached(from *node, up map[int]bool) map[partition.GUID]bool {
	seen := map[*node]bool{from: true}
	for before := 0; before != len(seen); {
		before = len(seen)
		for _, c := range t.cables {
			if up[c.link] && (seen[c.a.node] || seen[c.b.node]) {
				seen[c.a.node], seen[c.b.node] = true, true
			}
		}
	}
	ports := map[partition.GUID]bool{}
	for n := range seen {
		if !n.isSwitch {
			ports[n.portGUID()] = true
		}
	}
	return ports
}

// hasPort says whether the GUID is of an adapter's port.
func (t *topology) hasPort(guid partition.GUID) bool {
	return slices.ContainsFunc(t.nodes, func(n *node) bool { return !n.isSwitch && n.portGUID() == guid })
}

// adapters is the nodes that are adapters' ports, by GUID.
func (t *topology) adapters() []*node {
	return slices.SortedFunc(slices.Values(slices.DeleteFunc(slices.Clone(t.nodes), func(n *node) bool { return n.isSwitch })),
		func(a, b *node) int { return cmp.Compare(a.guid, b.guid) })
}

// same says whether the cables of the site are those that they were.
func (t *topology) same(links []fabric.Link) bool {
	return slices.EqualFunc(t.links, links, func(a, b fabric.Link) bool { return a.A == b.A && a.B == b.B })
}

// guid is made up from a node's name. The first byte says that it is nobody's by assignment, and the last is left for the
// ports: ibsim gives port n of an adapter the GUID that is n more.
func guid(name string) uint64 {
	sum := sha256.Sum256([]byte(name))
	return 0x02<<56 | binary.BigEndian.Uint64(sum[:8])>>16<<8
}

// id is the node's name in ibsim, in the form of ibnetdiscover.
func (n *node) id() string {
	if n.isSwitch {
		return fmt.Sprintf("S-%016x", n.guid)
	}
	return fmt.Sprintf("H-%016x", n.guid)
}

// portGUID is the GUID that ibsim gives an adapter's port.
func (n *node) portGUID() partition.GUID { return partition.GUID(n.guid + 1) }

// size is how many ports it has. Of a switch nothing says it, so it is the highest in use.
func (n *node) size() int { return slices.Max(slices.Collect(maps.Keys(n.ports))) }

func (p port) String() string { return fmt.Sprintf("%q[%d]", p.id(), p.number) }

// file is the topology as ibsim reads it, with every cable in.
func (t *topology) file(speed string) []byte {
	var b bytes.Buffer
	for _, n := range t.nodes {
		description := n.name[:min(len(n.name), maxDescription)]
		if n.isSwitch {
			fmt.Fprintf(&b, "switchguids=0x%016x\nSwitch\t%d %q\t\t# %q base port 0 lid 0 lmc 0\n",
				n.guid, n.size(), n.id(), description)
		} else {
			fmt.Fprintf(&b, "caguids=0x%016x\nCa\t%d %q\t\t# %q\n", n.guid, n.size(), n.id(), description)
		}
		for _, number := range slices.Sorted(maps.Keys(n.ports)) {
			fmt.Fprintf(&b, "[%d]\t%s\t\t# lid 0 4x%s\n", number, n.ports[number], speed)
		}
		b.WriteByte('\n')
	}
	return b.Bytes()
}
