// SPDX-License-Identifier: Apache-2.0

// Package wire is what goes between a software InfiniBand card and its switch: whole InfiniBand packets, each a datagram of UDP
// with the GUID of the port that sent it at its end, and the commands of the link. It knows no card and no switch.
//
// The format is that of pib, a driver by Minoru NAKAMURA (github.com/nminoru/pib).
package wire

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	// Version is that of the format, in the low four bits of a datagram's third byte. What an older reader would take for
	// something else needs the next one, and testdata/datagrams.txt, which the other side has too, needs what is new.
	Version = 0
	// Port is where a switch listens if nobody says another.
	Port = 8432
	// MaxSize is the longest datagram.
	MaxSize = 8196

	// Permissive is the LID of whoever is at the other end of the link.
	Permissive = 0xffff
	// Multicast is the first LID of a group.
	Multicast = 0xc000

	// MADSize is that of a management datagram.
	MADSize = 256

	// The fields of the LRH are in another order than the specification's: DLID, lane, next header, SLID and length.
	lrh      = 8
	grh      = 40
	bth      = 12
	deth     = 8
	icrc     = 4
	footer   = 8
	linkSize = lrh + 4 + footer

	noTransport = 0 // of the LRH's next header: a command of the link here
	local       = 2
	global      = 3

	sendOnly       = 0x64 // of an unreliable datagram
	everybody      = 0xffff
	generalKey     = 0x80010000 // the Q_Key of queue pair 1
	managementLane = 15 << 4    // the virtual lane of queue pair 0
)

// Command is a command of the link.
type Command uint32

// The commands. A card connects, disconnects and waits, and the rest is the switch's. docs/reference/credits.md has the last two,
// which an older reader drops.
const (
	Connect Command = 1 + iota
	ConnectAck
	Disconnect
	DisconnectAck
	Shutdown
	Waits  // a card keeps to Credit, and has sent so many bytes
	Credit // a card may have sent so many bytes
)

// NoLimit is the Bytes of a Credit where nothing is held back.
const NoLimit = math.MaxUint64

var (
	// ErrPacket is of a datagram that is no packet.
	ErrPacket = errors.New("wire: a datagram is no packet of InfiniBand")
	// ErrVersion is of a datagram in another version of the format.
	ErrVersion = fmt.Errorf("wire: a datagram is not of version %d of the format", Version)
)

// Packet is what a switch needs of one.
type Packet struct {
	Port       uint64  // the GUID of the card's port that sent it
	Command    Command // and Bytes at most, or 0
	Bytes      uint64  // of Waits and Credit
	DLID, SLID uint16
	Words      int // of 4 bytes, as counters have them
	Key        uint16
	Pair       uint32 // that it is for
	Payload    []byte // after the base transport header, with the padding
}

// Parse reads a datagram. The payload is a part of it.
func Parse(b []byte) (Packet, error) {
	if len(b) < linkSize {
		return Packet{}, ErrPacket
	}
	if is := b[2] & 0xf; is != Version { // before all else, as nobody knows what else is another
		return Packet{}, fmt.Errorf("%w, but of version %d", ErrVersion, is)
	}
	p := Packet{Port: binary.BigEndian.Uint64(b[len(b)-footer:]), DLID: binary.BigEndian.Uint16(b),
		SLID:  binary.BigEndian.Uint16(b[4:]),
		Words: int(binary.BigEndian.Uint16(b[6:]) & 0x7ff)}
	b = b[:len(b)-footer]
	if 4*p.Words != len(b) {
		return Packet{}, ErrPacket
	}
	at := lrh
	switch b[3] & 3 {
	case noTransport:
		p.Command = Command(binary.BigEndian.Uint32(b[lrh:]))
		size := lrh + 4
		if p.Command == Waits || p.Command == Credit {
			size += 8
		}
		if len(b) != size || p.Command < Connect || p.Command > Credit {
			return Packet{}, ErrPacket
		}
		if size > lrh+4 {
			p.Bytes = binary.BigEndian.Uint64(b[lrh+4:])
		}
		return p, nil
	case local:
	case global:
		at += grh
	default:
		return Packet{}, ErrPacket
	}
	if len(b) < at+bth+icrc {
		return Packet{}, ErrPacket
	}
	p.Key, p.Pair = binary.BigEndian.Uint16(b[at+2:]), binary.BigEndian.Uint32(b[at+4:])&0xffffff
	p.Payload = b[at+bth : len(b)-icrc]
	return p, nil
}

// MAD is the management datagram of a packet, and the queue pair that it is from. It is nil if there is none.
func (p Packet) MAD() (mad []byte, from uint32) {
	if p.Pair > 1 || len(p.Payload) != deth+MADSize {
		return nil, 0
	}
	return p.Payload[deth:], binary.BigEndian.Uint32(p.Payload[4:]) & 0xffffff
}

func begin(size int, next byte, dlid, slid uint16, guid uint64) []byte {
	b := make([]byte, size)
	b[2], b[3] = Version, next
	binary.BigEndian.PutUint16(b, dlid)
	binary.BigEndian.PutUint16(b[6:], uint16((size-footer)/4)) //nolint:gosec // two sizes, both small
	binary.BigEndian.PutUint16(b[4:], slid)
	binary.BigEndian.PutUint64(b[size-footer:], guid)
	return b
}

// Link is a command, from a port.
func Link(c Command, guid uint64) []byte {
	b := begin(linkSize, noTransport, Permissive, Permissive, guid)
	binary.BigEndian.PutUint32(b[lrh:], uint32(c))
	return b
}

// Count is Waits or Credit, from a port.
func Count(c Command, bytes, guid uint64) []byte {
	b := begin(linkSize+8, noTransport, Permissive, Permissive, guid)
	binary.BigEndian.PutUint32(b[lrh:], uint32(c))
	binary.BigEndian.PutUint64(b[lrh+4:], bytes)
	return b
}

// Data is a packet with so many bytes of zeros for a queue pair that is no manager's. Its size is a multiple of 4.
func Data(dlid, slid uint16, pair uint32, size int, guid uint64) []byte {
	b := begin(lrh+bth+size+icrc+footer, local, dlid, slid, guid)
	b[lrh] = sendOnly
	binary.BigEndian.PutUint16(b[lrh+2:], everybody)
	binary.BigEndian.PutUint32(b[lrh+4:], pair)
	return b
}

// Management is a packet with a management datagram of MADSize, to a queue pair 0 or 1 and from the same of the other side.
func Management(dlid, slid uint16, pair uint32, mad []byte, guid uint64) []byte {
	b := begin(lrh+bth+deth+MADSize+icrc+footer, local, dlid, slid, guid)
	t := b[lrh:]
	t[0] = sendOnly
	binary.BigEndian.PutUint16(t[2:], everybody)
	binary.BigEndian.PutUint32(t[4:], pair)
	binary.BigEndian.PutUint32(t[bth+4:], pair)
	if pair == 0 {
		b[2] |= managementLane
	} else {
		binary.BigEndian.PutUint32(t[bth:], generalKey)
	}
	copy(t[bth+deth:], mad)
	return b
}
