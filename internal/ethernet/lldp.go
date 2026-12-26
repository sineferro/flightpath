// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net"
	"slices"

	"github.com/sineferro/flightpath/fabric"
)

const (
	etherLLDP = 0x88cc

	lldpEvery = 30 // seconds
	lldpHold  = 4 * lldpEvery
	lldpFast  = 4 // so many, one each second, where there may be a new neighbour

	chassisIsMAC, portIsMAC, portIsInterface = 4, 3, 5
	abilityBridge                            = 1 << 2
)

// The kinds of LLDP's parts. Chassis, port and hold are in every frame, first and in this order.
const (
	partEnd, partChassis, partPort, partHold                = 0, 1, 2, 3
	partPortText, partSystem, partSystemText, partAbilities = 4, 5, 6, 7
)

var (
	nearest = []byte{0x01, 0x80, 0xc2, 0, 0, 0x0e}

	errLLDP = errors.New("ethernet: no LLDP that can be read")
)

// linkLocal says whether a frame is for the other end of its cable alone, as no bridge passes it on.
func linkLocal(frame []byte) bool {
	return bytes.Equal(frame[:5], nearest[:5]) && frame[5] < 0x10 || binary.BigEndian.Uint16(frame[12:]) == etherLLDP
}

// Neighbour is what a device at the other end of a cable says of itself. An address is as in 52:54:00:12:34:56.
type Neighbour struct {
	Chassis         string `json:"chassis"`
	Port            string `json:"port"`
	PortDescription string `json:"portDescription,omitempty"`
	System          string `json:"system,omitempty"`
	Remote          string `json:"remote,omitempty"` // what is wrong with a host's port on another computer
}

// switchMAC is made up from the switch's name. The first byte says that it is nobody's by assignment.
func switchMAC(name string) []byte {
	sum := sha256.Sum256([]byte(name))
	return append([]byte{0x02}, sum[:5]...)
}

// announcement is the frame by which a switch tells of itself at a port, with what the port's cable leads to.
func announcement(port, to fabric.End) []byte {
	mac := switchMAC(port.Enclosure)
	b := binary.BigEndian.AppendUint16(slices.Concat(nearest, mac), etherLLDP)
	part := func(kind uint16, value ...byte) {
		value = value[:min(len(value), 255)]                                               // the least that any of them may have
		b = append(binary.BigEndian.AppendUint16(b, kind<<9|uint16(len(value))), value...) //nolint:gosec // it is small
	}
	part(partChassis, append([]byte{chassisIsMAC}, mac...)...)
	part(partPort, append([]byte{portIsInterface}, port.Port...)...)
	part(partHold, 0, lldpHold)
	part(partPortText, []byte(to.Enclosure+"/"+to.Port)...)
	part(partSystem, []byte(port.Enclosure)...)
	part(partSystemText, []byte("a simulated switch")...)
	part(partAbilities, 0, abilityBridge, 0, abilityBridge)
	part(partEnd)
	return b
}

// readLLDP takes what follows a frame's header, and gives for how many seconds it holds.
func readLLDP(b []byte) (n Neighbour, hold int64, err error) {
	for at := partChassis; len(b) >= 2; at++ {
		head := binary.BigEndian.Uint16(b)
		kind, size := int(head>>9), int(head&0x1ff)
		if b = b[2:]; size > len(b) || at <= partHold && kind != at || kind != partEnd && kind <= partHold && size < 2 {
			return n, 0, errLLDP
		}
		value := b[:size]
		b = b[size:]
		switch kind {
		case partEnd:
			return n, hold, nil
		case partChassis:
			n.Chassis = idText(value, chassisIsMAC)
		case partPort:
			n.Port = idText(value, portIsMAC)
		case partHold:
			hold = int64(binary.BigEndian.Uint16(value))
		case partPortText:
			n.PortDescription = string(value)
		case partSystem:
			n.System = string(value)
		}
	}
	return n, 0, errLLDP
}

func idText(id []byte, isMAC byte) string {
	if id[0] == isMAC {
		return net.HardwareAddr(id[1:]).String()
	}
	return string(id[1:])
}
