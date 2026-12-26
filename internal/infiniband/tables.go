// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"time"

	"github.com/sineferro/flightpath/internal/infiniband/wire"
)

const (
	// ibsim's own, by a patch of third_party. It answers simTables once there is a change, and has written the file by then.
	simTables = 11
	simCount  = 12

	blockSize   = 64 // of an attribute, as of a part of a table
	groupBlock  = 32 // LIDs of groups in a block, with 16 ports each
	allGroups   = 1024
	settleAfter = 5 * time.Millisecond // a sweep of OpenSM's is a lot of changes

	stateInit   = 2
	stateArmed  = 3
	stateActive = 4
	linkUp      = 5
)

var (
	errTables  = errors.New("the tables that ibsim wrote are not whole")
	errOldSim  = errors.New("this ibsim does not tell its tables, which cards need: see scripts/build-ibsim.sh")
	errNoCount = errors.New("ibsim does not count what cards have sent")
)

// portInfo is the attribute as the specification has it.
type portInfo [blockSize]byte

func (p *portInfo) lid() uint16  { return binary.BigEndian.Uint16(p[16:]) }
func (p *portInfo) lids() uint16 { return 1 << (p[34] & 7) }
func (p *portInfo) state() byte  { return p[32] & 0xf }
func (p *portInfo) linkUp() bool { return p[33]>>4 == linkUp }

// enforces says whether a switch drops what comes in, or goes out, with a P_Key that the port does not have.
func (p *portInfo) enforces() (in, out bool) { return p[43]&8 != 0, p[43]&4 != 0 }

type portTables struct {
	info        portInfo
	keys        []byte
	reregisters uint32 // how often OpenSM asked the port's clients to register anew
}

type nodeTables struct {
	unicast []byte // the port by LID
	groups  []byte // blocks of masks of 16 ports
	masks   int    // that a LID has
	ports   []portTables
}

// group says whether what is for a LID of a group goes out at a port.
func (n *nodeTables) group(lid uint16, port int) bool {
	l := int(lid - wire.Multicast)
	at := (l/groupBlock*n.masks+port/16)*blockSize + l%groupBlock*2
	return port/16 < n.masks && at < len(n.groups) && binary.BigEndian.Uint16(n.groups[at:])>>(port%16)&1 != 0
}

// parseTables reads what ibsim wrote, by the GUID of each node. The ports of a switch begin with 0, and those of an adapter
// with 1, as they are numbered.
func parseTables(b []byte) (map[uint64]*nodeTables, error) {
	whole := true
	next := func(n int) []byte {
		if whole = whole && n >= 0 && n <= len(b); !whole {
			return make([]byte, 8)
		}
		at := b[:n:n]
		b = b[n:]
		return at
	}
	number := func() int { return int(binary.NativeEndian.Uint32(next(4))) }
	all := map[uint64]*nodeTables{}
	for left := number(); left > 0 && whole; left-- {
		n := &nodeTables{}
		all[binary.NativeEndian.Uint64(next(8))] = n
		const isSwitch = 2
		kind, ports, top, masks := number(), number(), number(), number()
		if ports > maxPort || masks > maxPort/16+1 {
			return nil, errTables
		}
		n.unicast, n.masks = next(top), masks
		n.groups = next(allGroups * masks * 2)
		n.ports = make([]portTables, ports+1)
		for i := range n.ports {
			if i == 0 && kind != isSwitch {
				continue
			}
			p := &n.ports[i]
			p.reregisters = uint32(number()) //nolint:gosec // it is one
			keys := number()
			copy(p.info[:], next(blockSize))
			p.keys = next(2 * keys)
		}
	}
	if !whole || len(b) > 0 {
		return nil, errTables
	}
	return all, nil
}

// watch gives the tables of ibsim as they are, and again after each change, until its socket is closed.
func (c *client) watch(ctx context.Context, file string, settled func(time.Duration) <-chan time.Time,
	have func(map[uint64]*nodeTables)) error {
	seen := binary.NativeEndian.AppendUint32(nil, 1<<32-1)
	for first := true; ; first = false {
		answer, err := c.ask(simTables, seen)
		if err != nil {
			return err
		}
		if first && string(answer[:4]) == string(seen) {
			return errOldSim // it gives a question back that it does not know
		}
		seen = append(seen[:0], answer[:4]...)
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		t, err := parseTables(b)
		if err != nil {
			return err
		}
		have(t)
		select {
		case <-settled(settleAfter):
		case <-ctx.Done():
			return nil
		}
	}
}
