// SPDX-License-Identifier: Apache-2.0

// Package partition holds the partitions of one fabric, on disk: a Domain those of an NVLink domain, a Subnet those of
// InfiniBand.
package partition

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"uuid"
)

// Why a change is refused. Nothing was changed.
var (
	ErrName    = errors.New("partition: the name is in use")
	ErrMember  = errors.New("partition: a member is in another partition")
	ErrGroups  = errors.New("partition: the domain has not so many multicast groups left")
	ErrUnknown = errors.New("partition: no partition has the id")
)

var errGroups = errors.New("partition: they have more multicast groups than the domain")

// Clients are known that take this id for a default partition, which a domain here does not have.
const notGiven = 32766

// Partition is a set of members that reach each other.
type Partition struct {
	ID      uint32 `json:"id"`
	Name    string `json:"name"`
	Members []GUID `json:"members"` // sorted
	Groups  uint32 `json:"groups"`  // the multicast groups that it may use
}

type domain struct {
	heading
	ID         string      `json:"domain"`
	Next       uint32      `json:"next"` // an id is never given twice
	Partitions []Partition `json:"partitions"`
}

// Domain is the partitions of an NVLink domain. It is safe for concurrent use.
type Domain struct {
	*kept[domain]
	groups uint32
}

// OpenDomain reads the domain's file, or begins a domain where there is none. The file's directory is the Domain's
// alone until it is closed. Fabric names the domain among all fabrics of the site, and partitions of another are refused. Groups
// is how many multicast groups the partitions may be given in all, 0 for no limit.
func OpenDomain(path, fabric string, groups uint32) (*Domain, error) {
	s := &Domain{groups: groups}
	var err error
	s.kept, err = keep(path, kind[domain]{
		fabric: fabric,
		empty:  func(h heading) domain { return domain{heading: h, ID: uuid.NewV4().String(), Next: 1} },
		read: func(b []byte) (domain, error) {
			d, err := readDomain(b)
			if err == nil && groups > 0 && d.used() > uint64(groups) {
				err = errGroups
			}
			return d, err
		},
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func readDomain(b []byte) (domain, error) {
	var d domain
	if json.Unmarshal(b, &d) != nil || d.Next == 0 {
		return domain{}, errDocument
	}
	if id, err := uuid.Parse(d.ID); err != nil || id == uuid.Nil() {
		return domain{}, errDocument
	}
	ids, members := map[uint32]bool{}, map[GUID]bool{}
	for _, p := range d.Partitions {
		if p.ID == 0 || p.ID >= d.Next || ids[p.ID] {
			return domain{}, errDocument
		}
		ids[p.ID] = true
		for _, m := range p.Members {
			if members[m] {
				return domain{}, errDocument
			}
			members[m] = true
		}
	}
	return d, nil
}

func (d domain) text() string { return indented(d) }

// ID is the domain's UUID, which is made up once.
func (s *Domain) ID() string {
	d, _ := s.look()
	return d.ID
}

// All is every partition, by id.
func (s *Domain) All() []Partition {
	d, _ := s.look()
	return d.clone().Partitions
}

func (d domain) clone() domain {
	d.Partitions = slices.Clone(d.Partitions)
	for i := range d.Partitions {
		d.Partitions[i].Members = slices.Clone(d.Partitions[i].Members)
	}
	return d
}

// Create makes a partition and gives its id. A name is of one partition, but any number may have none.
func (s *Domain) Create(ctx context.Context, name string, members []GUID, groups uint32) (uint32, error) {
	var id uint32
	err := s.change(ctx, func(d *domain) error {
		if name != "" && slices.ContainsFunc(d.Partitions, func(p Partition) bool { return p.Name == name }) {
			return ErrName
		}
		if s.groups > 0 && d.used()+uint64(groups) > uint64(s.groups) {
			return ErrGroups
		}
		if d.Next == notGiven {
			d.Next++
		}
		id = d.Next
		d.Partitions = append(d.Partitions, Partition{ID: id, Name: name, Groups: groups})
		d.Next++
		return d.add(len(d.Partitions)-1, members)
	})
	return id, err
}

// Delete takes a partition away, and does nothing where there is none.
func (s *Domain) Delete(ctx context.Context, id uint32) error {
	return s.change(ctx, func(d *domain) error {
		d.Partitions = slices.DeleteFunc(d.Partitions, func(p Partition) bool { return p.ID == id })
		return nil
	})
}

// Add gives a partition more members. It may have some of them already.
func (s *Domain) Add(ctx context.Context, id uint32, members []GUID) error {
	return s.change(ctx, func(d *domain) error {
		i, err := d.find(id)
		if err != nil {
			return err
		}
		return d.add(i, members)
	})
}

// Remove takes members out of a partition, which stays when none is left. It need not have all of them.
func (s *Domain) Remove(ctx context.Context, id uint32, members []GUID) error {
	return s.change(ctx, func(d *domain) error {
		i, err := d.find(id)
		if err != nil {
			return err
		}
		p := &d.Partitions[i]
		p.Members = slices.DeleteFunc(p.Members, func(m GUID) bool { return slices.Contains(members, m) })
		return nil
	})
}

func (d *domain) find(id uint32) (int, error) {
	i := slices.IndexFunc(d.Partitions, func(p Partition) bool { return p.ID == id })
	if i < 0 {
		return 0, ErrUnknown
	}
	return i, nil
}

func (d *domain) add(i int, members []GUID) error {
	for j, p := range d.Partitions {
		if j != i && slices.ContainsFunc(members, func(m GUID) bool { return slices.Contains(p.Members, m) }) {
			return ErrMember
		}
	}
	p := &d.Partitions[i]
	p.Members = append(p.Members, members...)
	slices.Sort(p.Members)
	p.Members = slices.Compact(p.Members)
	return nil
}

// used is how many multicast groups the partitions have.
func (d domain) used() uint64 {
	var used uint64
	for _, p := range d.Partitions {
		used += uint64(p.Groups)
	}
	return used
}
