// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
)

// Why a change of a Subnet is refused. Nothing was changed.
var (
	ErrEmpty = errors.New("partition: a new partition has at least one member, as one goes with its last")
	ErrKey   = errors.New("partition: a partition's P_Key is from 0x1 to 0x7ffe, as 0x7fff is that of the default one")
	ErrPort  = errors.New("partition: the fabric has no such port")
	ErrFull  = errors.New("partition: a port has no room for another P_Key")
)

// Keyed is a partition of an InfiniBand subnet: those that have its P_Key. A port may be in several.
type Keyed struct {
	Key     PKey     `json:"key"`
	Name    string   `json:"name"`
	IPoIB   bool     `json:"ipoib"`
	QoS     QoS      `json:"qos,omitzero"`
	Members []Member `json:"members"` // by GUID
}

// QoS is what somebody wants for the traffic of a partition, none of it where nobody said. It is kept, and nothing acts on it.
type QoS struct {
	MTU          int     `json:"mtu"` // in KiB
	ServiceLevel int     `json:"service_level"`
	Rate         float64 `json:"rate"` // in Gb/s
}

// Member is a port in a partition.
type Member struct {
	GUID GUID `json:"guid"`
	Full bool `json:"full"` // or limited: two limited members do not reach each other
	// The key is the first in the port's table, in place of the default one. Of several, OpenSM takes the highest.
	Index0 bool `json:"index0"`
}

type subnet struct {
	heading
	Partitions []Keyed `json:"partitions"`
}

// Subnet is the partitions of an InfiniBand subnet, but for the default one, which is there always. It is safe for concurrent
// use.
type Subnet struct {
	*kept[subnet]
	known func(guid GUID) bool
	keys  int
}

// OpenSubnet does for a subnet what OpenDomain does for a domain. Known says whether the fabric has a port, and keys is how many
// partitions a port may be in. That is asked of a change alone: what the file has is kept as it is.
func OpenSubnet(path, fabric string, known func(guid GUID) bool, keys int) (*Subnet, error) {
	s := &Subnet{known: known, keys: keys}
	var err error
	s.kept, err = keep(path, kind[subnet]{fabric: fabric, empty: func(h heading) subnet { return subnet{heading: h} },
		read: readSubnet})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func readSubnet(b []byte) (subnet, error) {
	var d subnet
	if json.Unmarshal(b, &d) != nil {
		return subnet{}, errDocument
	}
	// Find goes by the order, and so none is there twice.
	key := PKey(0)
	for _, p := range d.Partitions {
		if p.Key <= key || !given(p.Key) {
			return subnet{}, errDocument
		}
		if key = p.Key; len(p.Members) == 0 {
			return subnet{}, errDocument
		}
		guid := GUID(0)
		for _, m := range p.Members {
			if m.GUID <= guid {
				return subnet{}, errDocument
			}
			guid = m.GUID
		}
	}
	return d, nil
}

// given says whether a partition may have the key. OpenSM makes up another one for 0.
func given(key PKey) bool { return key > 0 && key < DefaultKey }

func (d subnet) text() string { return indented(d) }

func (d subnet) clone() subnet {
	d.Partitions = slices.Clone(d.Partitions)
	for i := range d.Partitions {
		d.Partitions[i].Members = slices.Clone(d.Partitions[i].Members)
	}
	return d
}

// All is every partition by key, and a channel that is closed once they are others.
func (s *Subnet) All() ([]Keyed, <-chan struct{}) {
	d, replaced := s.look()
	return d.clone().Partitions, replaced
}

// Add makes the partition, for which it takes a member, or gives the one that has its key the members, and IPoIB as it says. A
// member that is there already is changed. The name and the QoS of one that is there stay.
func (s *Subnet) Add(ctx context.Context, p Keyed) error {
	if !given(p.Key) {
		return ErrKey
	}
	for _, m := range p.Members {
		if m.GUID == 0 || !s.known(m.GUID) {
			return ErrPort
		}
	}
	return s.change(ctx, func(d *subnet) error {
		i, there := d.find(p.Key)
		if !there {
			if len(p.Members) == 0 {
				return ErrEmpty
			}
			d.Partitions = slices.Insert(d.Partitions, i, Keyed{Key: p.Key, Name: p.Name, QoS: p.QoS})
		}
		in := map[GUID]int{} // how many partitions a port is in
		for _, other := range d.Partitions {
			for _, m := range other.Members {
				in[m.GUID]++
			}
		}
		to := &d.Partitions[i]
		to.IPoIB = p.IPoIB
		for _, m := range p.Members {
			at, there := slices.BinarySearchFunc(to.Members, m, func(a, b Member) int { return cmp.Compare(a.GUID, b.GUID) })
			switch {
			case there:
				to.Members[at] = m
			case in[m.GUID] >= s.keys:
				return ErrFull
			default:
				to.Members = slices.Insert(to.Members, at, m)
			}
		}
		return nil
	})
}

// SetQoS gives a partition that is there another one.
func (s *Subnet) SetQoS(ctx context.Context, key PKey, q QoS) error {
	if !given(key) {
		return ErrKey
	}
	return s.change(ctx, func(d *subnet) error {
		i, there := d.find(key)
		if !there {
			return ErrUnknown
		}
		d.Partitions[i].QoS = q
		return nil
	})
}

// Remove takes ports out of a partition, which goes with its last member. It need not have all of them, nor be there.
func (s *Subnet) Remove(ctx context.Context, key PKey, guids []GUID) error {
	if !given(key) {
		return ErrKey
	}
	return s.change(ctx, func(d *subnet) error {
		i, there := d.find(key)
		if !there {
			return nil
		}
		p := &d.Partitions[i]
		p.Members = slices.DeleteFunc(p.Members, func(m Member) bool { return slices.Contains(guids, m.GUID) })
		if len(p.Members) == 0 {
			d.Partitions = slices.Delete(d.Partitions, i, i+1)
		}
		return nil
	})
}

func (d *subnet) find(key PKey) (int, bool) {
	return slices.BinarySearchFunc(d.Partitions, key, func(p Keyed, key PKey) int { return cmp.Compare(p.Key, key) })
}
