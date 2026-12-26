// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sineferro/flightpath/internal/partition"
)

// maxKeys is how many P_Keys a port has room for beside the default one. The tables of ibsim's adapters, and of the switches'
// ports, have 64 places. OpenSM leaves out what is more, and says so in its log alone.
const maxKeys = 63

// cardKeys is how many places the table of a card has. A P_Key that OpenSM puts behind them is not in the card.
const cardKeys = blockSize / 2

// Partitions opens those of the fabric, and has the fabric's directory for this process alone until they are closed.
func (f *Fabric) Partitions() (*partition.Subnet, error) {
	path, name := filepath.Join(f.Dir, "partitions.json"), "infiniband/"+f.Manager.Enclosure+"/"+f.Manager.Port
	return partition.OpenSubnet(path, name, f.topology.hasPort, maxKeys)
}

func (f *Fabric) partitionsPath() string { return filepath.Join(f.Dir, "partitions.conf") }

// writePartitions replaces the file as a whole, as OpenSM may read it at any time.
func (f *Fabric) writePartitions(text []byte) error {
	next := f.partitionsPath() + ".new"
	if err := os.WriteFile(next, text, 0o600); err != nil {
		return err
	}
	return os.Rename(next, f.partitionsPath())
}

// partitionsFile is what OpenSM is to read. An error anywhere in it would have OpenSM drop every partition, so it is of the
// simplest: a line for each member, as OpenSM joins those of one key and reads no more than 4 KiB as a line. A name is in none,
// as it may have what ends a word there, and OpenSM only logs it. OpenSM passes over a port that it does not find.
func partitionsFile(partitions []partition.Keyed) []byte {
	var b bytes.Buffer
	// That is what OpenSM does without a file. With one that does not say it, every port but its own is a limited member.
	b.WriteString("Default=0x7fff, ipoib : ALL=full ;\n")
	for _, p := range partitions {
		for _, m := range p.Members {
			flags, membership := "", "limited"
			if p.IPoIB {
				flags += ", ipoib"
			}
			if m.Index0 {
				flags += ", indx0"
			}
			if m.Full {
				membership = "full"
			}
			fmt.Fprintf(&b, "0x%04x%s : 0x%016x=%s ;\n", p.Key, flags, m.GUID, membership)
		}
	}
	return b.Bytes()
}

// keySlots is how many places in its table each port may have used up, the default P_Key's among them. OpenSM remembers the
// place of each P_Key that a port had since it was started, and a new one gets the next place, also where one before it is
// free. Once they are used up it takes a free one, but not for the default P_Key. That moves when another one is to be the
// first, and would be lost. So the count may be too high and never too low: it has what is new to a port, and each change of
// who is first.
type keySlots struct {
	used map[partition.GUID]int
	has  map[partition.GUID]*keys
}

// keys is what a port has beside the default P_Key.
type keys struct {
	all   map[partition.PKey]bool
	first partition.PKey // 0 for the default one
}

// take is for what OpenSM is to read next. The first is for tables that are empty.
func (p *keySlots) take(all []partition.Keyed) {
	before := p.has
	p.has = map[partition.GUID]*keys{}
	for _, of := range all { // by key, so that the highest is the first, as in OpenSM
		for _, m := range of.Members {
			if p.has[m.GUID] == nil {
				p.has[m.GUID] = &keys{all: map[partition.PKey]bool{}}
			}
			p.has[m.GUID].all[of.Key] = true
			if m.Index0 {
				p.has[m.GUID].first = of.Key
			}
		}
	}
	if before == nil {
		p.used = map[partition.GUID]int{}
		for guid := range p.has {
			p.used[guid] = p.least(guid)
		}
		return
	}
	for guid, now := range p.has {
		old := before[guid]
		if old == nil {
			old = &keys{}
		}
		p.used[guid] = max(p.used[guid], 1)
		for key := range now.all {
			if !old.all[key] {
				p.used[guid]++
			}
		}
		if now.first != old.first {
			p.used[guid]++
		}
	}
}

func (p *keySlots) least(guid partition.GUID) int {
	if p.has[guid] == nil {
		return 1
	}
	return 1 + len(p.has[guid].all)
}

// crowded says whether a port of these, or any port for nil, is out of places, and new ones would help. That is where a card has
// no more, but for a port with more P_Keys than a card has room for.
func (p *keySlots) crowded(ports map[partition.GUID]bool) bool {
	for guid, used := range p.used {
		room, least := cardKeys, p.least(guid)
		if least > cardKeys {
			room = max(maxKeys+1, least)
		}
		if (ports == nil || ports[guid]) && used > room {
			return true
		}
	}
	return false
}

// renewed is for ports whose P_Keys all have new places, without a gap.
func (p *keySlots) renewed(ports map[partition.GUID]bool) {
	for guid := range ports {
		p.used[guid] = p.least(guid)
	}
}
