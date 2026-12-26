// SPDX-License-Identifier: Apache-2.0

// Package tunnel is what goes over UDP between flightpath's Ethernet switches and the ports of hosts on other computers: frames,
// in parts that need no fragments of IP, and what says that a port is there. It has no secrets and proves nothing.
package tunnel

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
)

const (
	// MaxSize is the longest datagram. With the headers of IPv6 and UDP it has the 1280 bytes that every network of IPv6 passes.
	MaxSize = 1232
	// MaxName is the longest name of a port.
	MaxName = 512
	// MaxFrame is the longest frame.
	MaxFrame = maxParts * partSize

	header   = 26
	partSize = MaxSize - header
	maxParts = 8
	slots    = 16
	magic    = 0xf17e
	version  = 1
)

// Kind is what a datagram is.
type Kind byte

// The kinds. A host's end says hello each second, and has an answer each time, and one more when the link of its port changes.
const (
	Hello Kind = 1 + iota
	Answer
	Part
)

// Status is what is answered to a hello.
type Status byte

// The answers.
const (
	Joined   Status = 1 + iota
	Unknown         // no cable of the site ends there, or the port is not one of other computers
	Taken           // another has the port
	Unlinked        // as Joined, and the port has no link: its cable is out, or what is at its other end has no power
)

// ErrDatagram is of what is no datagram of this package.
var ErrDatagram = errors.New("tunnel: this is no datagram of a port")

// ErrVersion is of a datagram of this package in another version than this one, of which nothing more is known.
var ErrVersion = errors.New("tunnel: this is a datagram of another version")

// Datagram is one that was read.
type Datagram struct {
	Kind   Kind
	Port   uint64 // the ID of its name
	Run    uint64 // of the program that sent it, another each time that it starts
	Name   string // of a Hello
	Status Status // of an Answer

	number       uint32
	index, count int
	part         []byte
}

// ID is what a port is known by in each datagram. It is the same in every run.
func ID(name string) uint64 {
	sum := sha256.Sum256([]byte(name))
	return binary.BigEndian.Uint64(sum[:])
}

func begin(b []byte, kind Kind, port, run uint64, number uint32, index, count int) []byte {
	b = append(binary.BigEndian.AppendUint16(b, magic), version, byte(kind))
	b = binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(b, port), run)
	return append(binary.BigEndian.AppendUint32(b, number), byte(index), byte(count)) //nolint:gosec // both are small
}

// SayHello is the datagram by which a host's end asks for its port, and keeps it.
func SayHello(name string, run uint64) []byte {
	return append(begin(nil, Hello, ID(name), run, 0, 0, 1), name...)
}

// SayAnswer is the answer to it. It is no longer than a hello is.
func SayAnswer(port, run uint64, s Status) []byte {
	return append(begin(nil, Answer, port, run, 0, 0, 1), byte(s))
}

// Split gives the datagrams of a frame, one after the other in the same memory. No two frames of a run and a port have the same
// number for a long time.
func Split(frame []byte, port, run uint64, number uint32, send func([]byte)) {
	if len(frame) == 0 || len(frame) > MaxFrame {
		return
	}
	count := (len(frame) + partSize - 1) / partSize
	b, i := make([]byte, 0, MaxSize), 0
	for part := range slices.Chunk(frame, partSize) {
		send(append(begin(b, Part, port, run, number, i, count), part...))
		i++
	}
}

// Parse reads a datagram. The part of a frame stays in the memory of b.
func Parse(b []byte) (d Datagram, err error) {
	switch {
	case len(b) < 3 || binary.BigEndian.Uint16(b) != magic:
		return d, ErrDatagram
	case b[2] != version:
		return d, ErrVersion
	case len(b) <= header || len(b) > MaxSize:
		return d, ErrDatagram
	}
	d = Datagram{Kind: Kind(b[3]), Port: binary.BigEndian.Uint64(b[4:]), Run: binary.BigEndian.Uint64(b[12:]),
		number: binary.BigEndian.Uint32(b[20:]), index: int(b[24]), count: int(b[25])}
	rest, ok := b[header:], false
	switch d.Kind {
	case Hello:
		d.Name = string(rest)
		ok = len(rest) <= MaxName && ID(d.Name) == d.Port
	case Answer:
		d.Status = Status(rest[0])
		ok = len(rest) == 1 && d.Status >= Joined && d.Status <= Unlinked
	case Part:
		d.part = rest
		ok = d.count <= maxParts && d.index < d.count && (d.index == d.count-1 || len(rest) == partSize)
	}
	if !ok {
		return Datagram{}, ErrDatagram
	}
	return d, nil
}

// Frames makes frames of the parts from one run of one port. It keeps a few that are not whole, as parts may come in another
// order. A frame that lost a part is lost.
type Frames [slots]struct {
	number      uint32
	count, size int
	have        uint
	frame       []byte
}

// Add gives the frame that a part makes whole, or nil.
func (f *Frames) Add(d Datagram) []byte {
	if d.Kind != Part {
		return nil
	}
	if d.count == 1 {
		return slices.Clone(d.part)
	}
	s := &f[d.number%slots]
	if s.frame == nil || s.number != d.number || s.count != d.count {
		s.number, s.count, s.have, s.frame = d.number, d.count, 0, make([]byte, d.count*partSize)
	}
	copy(s.frame[d.index*partSize:], d.part)
	if s.have |= 1 << d.index; d.index == d.count-1 {
		s.size = d.index*partSize + len(d.part)
	}
	if s.have != 1<<d.count-1 {
		return nil
	}
	whole := s.frame[:s.size]
	s.frame = nil
	return whole
}
