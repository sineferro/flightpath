// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// GUID is a GPU's id in an NVLink fabric, or that of an adapter's port in one of InfiniBand.
type GUID uint64

// PKey is a partition's key in an InfiniBand subnet, without the bit of a full member.
type PKey uint16

// DefaultKey is that of the partition that is there always.
const DefaultKey PKey = 0x7fff

// Files have both as texts, as a JSON number of 64 bits is not read the same by every program. A GUID has the form in which a
// card is told its own, and may be read in the one that diagnostic programs write.
// Neither is a fmt.Stringer, as %x would then print the digits of its text.

// MarshalText is an encoding.TextMarshaler's.
func (g GUID) MarshalText() ([]byte, error) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(g))
	return []byte(net.HardwareAddr(b[:]).String()), nil
}

// MarshalText is an encoding.TextMarshaler's.
func (k PKey) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "0x%04x", k), nil }

// UnmarshalText is an encoding.TextUnmarshaler's.
func (g *GUID) UnmarshalText(b []byte) error {
	v, err := strconv.ParseUint(strings.ReplaceAll(strings.TrimPrefix(string(b), "0x"), ":", ""), 16, 64)
	*g = GUID(v)
	if colons, _ := g.MarshalText(); err != nil || string(colons) != string(b) && fmt.Sprintf("0x%016x", v) != string(b) {
		return errID
	}
	return nil
}

// UnmarshalText is an encoding.TextUnmarshaler's.
func (k *PKey) UnmarshalText(b []byte) error {
	v, err := strconv.ParseUint(string(b), 0, 16)
	if *k = PKey(v); err != nil || fmt.Sprintf("0x%04x", v) != string(b) {
		return errID
	}
	return nil
}

var errID = errors.New("partition: a GUID is as 02:00:00:00:00:00:00:01 or 0x and 16 digits, and a P_Key 0x and 4, in lower case")
