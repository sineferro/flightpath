// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/partition"
)

// Data is for the cards of guests, which send data: the address that they send it to, and their ports. The zero is for none.
type Data struct {
	Listen string // host:port, UDP over IPv4
	Ports  []DataPort
}

// DataPort is an adapter's port that a card is at.
type DataPort struct {
	At   fabric.End
	GUID string // the port's, as 02:00:00:00:00:00:71:01, "" for the one that is made of its name
}

// ParseDataPort takes "host-1/hca0", and "host-1/hca0=02:00:00:00:00:00:71:01". What is wrong with a GUID is for CheckPorts.
func ParseDataPort(text string) (DataPort, error) {
	port, guid, given := strings.Cut(text, "=")
	enclosure, port, _ := strings.Cut(port, "/")
	if enclosure == "" || port == "" || given && guid == "" {
		return DataPort{}, fmt.Errorf("%q is not ENCLOSURE/PORT or ENCLOSURE/PORT=GUID", text)
	}
	return DataPort{fabric.End{Enclosure: enclosure, Port: port}, guid}, nil
}

func (p DataPort) name() string { return p.At.Enclosure + "/" + p.At.Port }

const groupBit = 1 << 56 // of an address of IEEE, which is then of several

// guid is the one that is given, 0 for none. The adapter's is one less, and OpenSM passes over a node that has 0.
func (p DataPort) guid() (guid partition.GUID, err error) {
	if p.GUID == "" {
		return 0, nil
	}
	switch err := guid.UnmarshalText([]byte(p.GUID)); {
	case err != nil:
		return 0, fmt.Errorf("%s: %q is no GUID, which is as 02:00:00:00:00:00:71:01, in lower case", p.name(), p.GUID)
	case guid <= 1 || (guid|(guid-1))&groupBit != 0:
		return 0, fmt.Errorf("%s: %s is the GUID of no port, as it or the one before it, which is the adapter's, is 0 or has "+
			"an odd first byte, as that of a group", p.name(), p.GUID)
	}
	return guid, nil
}

// CheckListen finds what is wrong with the address, or that it is there without a port or missing.
func (d Data) CheckListen() error {
	switch {
	case d.Listen == "" && len(d.Ports) > 0:
		return errors.New("there are ports of cards, and no address that they send data to")
	case d.Listen == "":
		return nil
	case len(d.Ports) == 0:
		return errors.New("there is an address for data, and no port of a card that sends any")
	}
	host, port, err := net.SplitHostPort(d.Listen)
	_, noNumber := strconv.ParseUint(port, 10, 16)
	if ip, noIP := netip.ParseAddr(host); err != nil || noNumber != nil || noIP == nil && !ip.Unmap().Is4() {
		return fmt.Errorf("%q is not HOST:PORT, of IPv4", d.Listen)
	}
	return nil
}

// CheckPorts finds what is wrong with the ports by themselves.
func (d Data) CheckPorts() error {
	seen, has := map[fabric.End]bool{}, owners{}
	for _, p := range d.Ports {
		if seen[p.At] {
			return fmt.Errorf("%s is there twice", p.name())
		}
		seen[p.At] = true
		guid, err := p.guid()
		if err != nil {
			return err
		}
		if guid != 0 {
			if err := has.add(p.name(), uint64(guid)-1, uint64(guid)); err != nil {
				return err
			}
		}
	}
	return nil
}

// owners is who has a GUID.
type owners map[uint64]string

func (o owners) add(name string, guids ...uint64) error {
	for _, guid := range guids {
		if other, taken := o[guid]; taken {
			text, _ := partition.GUID(guid).MarshalText() //nolint:errcheck // it has none
			return fmt.Errorf("%s and %s would both have the GUID %s: give another one, or rename one. An adapter has the GUID "+
				"before its port's, and one that nobody gives is made of the name", other, name, text)
		}
		o[guid] = name
	}
	return nil
}

// give has the ports have their GUIDs. No two things of the fabric have one.
func (t *topology) give(ports []DataPort) error {
	for _, p := range ports {
		if _, ok := t.find(p.At); !ok {
			return fmt.Errorf("no cable ends at an adapter's port %s, for a card", p.name())
		}
		guid, err := p.guid()
		if err != nil {
			return err
		}
		if guid != 0 {
			t.adapter(p.At).guid = uint64(guid) - 1
		}
	}
	has := owners{}
	for _, n := range t.nodes {
		own := []uint64{n.guid}
		if !n.isSwitch {
			own = append(own, uint64(n.portGUID()))
		}
		if err := has.add(n.name, own...); err != nil {
			return err
		}
	}
	return nil
}

// hasRoom gives an error where ibsim has no place for each card, for OpenSM and for a diagnostic program.
func (f *Fabric) hasRoom(places int) error {
	cards := len(f.Data.Ports)
	if need := cards + 2; cards > 0 && need > places {
		return fmt.Errorf("%d cards, OpenSM and a diagnostic program need %d places, and this ibsim has %d: "+
			"one that scripts/build-ibsim.sh builds has 1000", cards, need, places)
	}
	return nil
}

// join gives each card its place at ibsim, and is their switch until leave. Without an address for them there is no hub.
func (f *Fabric) join(ctx context.Context, log *slog.Logger) (h *hub, leave func(), err error) {
	if f.Data.Listen == "" {
		return nil, func() {}, nil
	}
	if h, err = f.openHub(log); err != nil {
		return nil, nil, err
	}
	over, ctx := held.New(ctx)
	var others []*client
	leave = func() {
		over.End()
		h.leave()
		for _, m := range h.cards {
			m.close()
		}
		for _, p := range others {
			p.close()
		}
		over.Wait()
		select {
		case <-h.joined: // since the last time that it was kept
			h.keep()
		default:
		}
	}
	id := uint32(firstClient)
	for _, of := range f.Data.Ports {
		n := f.topology.adapter(of.At)
		// Questions of others to the port of OpenSM are for OpenSM.
		p, err := connect(f.socket, n, id, n != f.at())
		if err != nil {
			leave()
			return nil, nil, fmt.Errorf("the card %s: %w", n.name, err)
		}
		id++
		m := &member{client: p, port: port{n, 1}, guid: uint64(n.portGUID()), name: n.name,
			asked: make(chan []byte, maxAsked), before: map[netip.AddrPort]bool{}}
		h.cards[m.guid], h.at[n] = m, m
	}
	for range 2 {
		p, err := controls(f.socket, id)
		if err != nil {
			leave()
			return nil, nil, err
		}
		id++
		others = append(others, p)
	}
	h.recall()
	h.serve(ctx, others[0], others[1], over)
	return h, leave, nil
}
