// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/ipv4"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/libhootl/net/iblink"
)

// steps are the limits that Measure tries, in bytes a second. Each has so many runs.
var steps = []int64{10_000_000, 20_000_000, 30_000_000, 50_000_000, 100_000_000, 200_000_000, 300_000_000, 500_000_000}

const (
	stepRuns   = 3
	runSettles = 100 * time.Millisecond

	probeWindow = 256 // packets that wait for an answer
	probeEvery  = 4   // packets have one
	probeData   = 4096
	pairOfData  = 2
	pairOfAck   = 3
)

// Measure finds the highest limit that this computer holds as it is now, up to the first that it does not, and 0 if it is none.
// Four cards of its own send to each other over two leaves and two spines, so that every cable is full both ways. It is over in
// half a minute at most, and tells of each run.
func Measure(ctx context.Context, tell func(limit int64, p fabric.Period)) (best int64, err error) {
	if err := Supported(); err != nil {
		return 0, err
	}
	return climb(func(limit int64) (fabric.Period, error) { return measure(ctx, limit) }, tell)
}

func climb(run func(limit int64) (fabric.Period, error), tell func(limit int64, p fabric.Period)) (best int64, err error) {
	for _, limit := range steps {
		for range stepRuns {
			p, err := run(limit)
			if err != nil {
				return 0, err
			}
			tell(limit, p)
			if p.Verdict != fabric.Kept {
				return best, nil
			}
		}
		best = limit
	}
	return best, nil
}

func measure(ctx context.Context, limit int64) (p fabric.Period, err error) {
	h, err := newProbed(limit)
	if err != nil {
		return p, err
	}
	group, ctx := held.New(ctx)
	defer group.Wait()
	defer h.leave()
	defer group.End()
	group.Go(func() { h.read(ctx) })
	group.Go(func() { h.write(ctx) })
	group.Go(h.goOn)
	all := make([]*probe, 4)
	for i := range all { // each is there before one sends, as what is sent to nobody is a packet that the other never answers
		c, err := newProbe(h.conn.LocalAddr(), uint64(h.fabric.topology.adapter(h.links[i].A).portGUID()), probeLID(i),
			probeLID((i+2)%4))
		if err != nil {
			return p, err
		}
		group.After(ctx, func() { c.conn.Close() })
		all[i] = c
	}
	for _, c := range all {
		group.Go(c.serve)
	}
	for _, d := range []time.Duration{runSettles, minPeriod + runSettles} {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return p, errors.Join(group.Err(), ctx.Err())
		}
		p = h.period()
	}
	return p, nil
}

func probeLID(host int) uint16 { return uint16(host + 1) } //nolint:gosec // there are four

// newProbed is a hub without ibsim, whose tables are as a subnet manager would have them. Its first four links are
// those of the hosts, two at each leaf, which have a spine each for what is sent to them.
func newProbed(limit int64) (*hub, error) {
	const hosts = 4
	end := func(name string, port int) fabric.End {
		return fabric.End{Enclosure: name, Port: fmt.Sprintf("p%d", port)}
	}
	var links []fabric.Link
	for i := range hosts {
		links = append(links, fabric.Link{A: fabric.End{Enclosure: fmt.Sprintf("host-%d", i+1), Port: "hca0"},
			B: end(fmt.Sprintf("leaf-%d", i/2+1), i%2+1), Up: true})
	}
	for i := range hosts {
		leaf, spine := fmt.Sprintf("leaf-%d", i/2+1), fmt.Sprintf("spine-%d", i%2+1)
		links = append(links, fabric.Link{A: end(leaf, i%2+3), B: end(spine, i/2+1), Up: true})
	}
	t, err := newTopology(links, func(e fabric.End) bool { return e.Port == "hca0" }, cabledSwitchPort)
	if err != nil {
		return nil, err
	}
	h, err := (&Fabric{Config: Config{Data: Data{Listen: "127.0.0.1:0"}, Limits: Limits{Each: limit}}, topology: t}).
		openHub(slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, err
	}
	h.tables, h.links = map[uint64]*nodeTables{}, links
	for _, n := range t.nodes {
		of := &nodeTables{ports: make([]portTables, n.size()+1), unicast: make([]byte, hosts+1)}
		for i := range of.ports {
			of.ports[i].info[32], of.ports[i].info[33] = stateActive, linkUp<<4
		}
		h.tables[n.guid] = of
	}
	for i := range hosts {
		n, lid := t.adapter(links[i].A), probeLID(i)
		binary.BigEndian.PutUint16(h.tables[n.guid].ports[1].info[16:], lid)
		m := &member{port: port{n, 1}, guid: uint64(n.portGUID()), name: n.name, asked: make(chan []byte, maxAsked),
			before: map[netip.AddrPort]bool{}}
		h.cards[m.guid], h.at[n] = m, m
		leaf, spine := n.ports[1], n.ports[1].ports[i%2+3]
		h.tables[leaf.guid].unicast[lid] = byte(leaf.number) //nolint:gosec // there are four
		h.tables[spine.guid].unicast[lid] = byte(i/2 + 1)
		h.tables[spine.ports[2-i/2].guid].unicast[lid] = byte(i%2 + 3)
	}
	h.follow(nil, links)
	return h, nil
}

// probe is a card that waits: docs/reference/credits.md has its side of it. It sends all that it may to another, which answers
// some of it.
type probe struct {
	conn       *net.UDPConn
	packets    *ipv4.PacketConn
	guid       uint64
	data, ack  []byte
	in, out    []ipv4.Message
	sent, may  uint64 // bytes
	next, base uint64 // packets: how many it has sent, and how many the other one has
	got, told  uint64 // packets that came, and those that it has answered
}

func newProbe(hub net.Addr, guid uint64, lid, to uint16) (*probe, error) {
	conn, err := net.DialUDP("udp4", nil, hub.(*net.UDPAddr))
	if err != nil {
		return nil, err
	}
	conn.SetReadBuffer(readBuffer)  //nolint:errcheck // it gets what there is
	conn.SetWriteBuffer(readBuffer) //nolint:errcheck // as above
	c := &probe{conn: conn, packets: ipv4.NewPacketConn(conn), guid: guid, data: dataPacket(to, lid, pairOfData, probeData, guid),
		ack: dataPacket(to, lid, pairOfAck, 8, guid), in: make([]ipv4.Message, burst), out: make([]ipv4.Message, 0, burst)}
	for i := range c.in {
		c.in[i].Buffers = [][]byte{make([]byte, iblink.MaxSize)}
	}
	if _, err := conn.Write(iblink.Link(iblink.Connect, guid)); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

const baseSize = 12 // of the header that each packet's body starts with

// dataPacket is one with so many bytes of zeros behind that header, for a queue pair that is no manager's.
func dataPacket(to, from uint16, pair uint32, size int, sender uint64) []byte {
	const sendOnly, everybody = 0x64, 0xffff
	b := make([]byte, iblink.Room+baseSize+size, iblink.Room+baseSize+size+iblink.Behind)
	body := b[iblink.Room:]
	body[0] = sendOnly
	binary.BigEndian.PutUint16(body[2:], everybody)
	binary.BigEndian.PutUint32(body[4:], pair)
	return iblink.Wrap(b, iblink.Local{To: to, From: from}, nil, sender)
}

func (c *probe) serve() {
	for {
		c.fill()
		const again = 10 * time.Millisecond
		c.conn.SetReadDeadline(time.Now().Add(again)) //nolint:errcheck // it may be closed
		n, err := c.packets.ReadBatch(c.in, 0)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if n <= 0 { // what it knows may be out of date, as a datagram was lost
			c.conn.Write(iblink.Total(iblink.Waits, c.sent, c.guid)) //nolint:errcheck // it asks again
		}
		for _, m := range c.in[:max(n, 0)] {
			if p, err := iblink.Parse(m.Buffers[0][:m.N]); err == nil {
				c.take(p)
			}
		}
	}
}

func (c *probe) take(p iblink.Packet) {
	switch {
	case p.Command == iblink.ConnectAck:
		c.conn.Write(iblink.Total(iblink.Waits, c.sent, c.guid)) //nolint:errcheck // it asks again
	case p.Command == iblink.Credit:
		c.may = p.Total
	case p.Pair == pairOfData:
		c.got++
	case p.Pair == pairOfAck:
		c.base = binary.BigEndian.Uint64(p.Body[baseSize:])
	}
}

// fill sends all that it may, answers first.
func (c *probe) fill() {
	if c.got >= c.told+probeEvery {
		answer := bytes.Clone(c.ack)
		if binary.BigEndian.PutUint64(answer[len(answer)-20:], c.got); c.push(answer) {
			c.told = c.got
		}
	}
	for c.next < c.base+probeWindow && c.push(c.data) {
		c.next++
	}
	c.flush()
}

func (c *probe) push(datagram []byte) bool {
	size := iblink.Counted(datagram)
	if c.sent+size > c.may {
		return false
	}
	c.sent += size
	c.out = append(c.out, ipv4.Message{Buffers: [][]byte{datagram}})
	if len(c.out) == cap(c.out) {
		c.flush()
	}
	return true
}

func (c *probe) flush() {
	for at := 0; at < len(c.out); {
		n, err := c.packets.WriteBatch(c.out[at:], 0)
		if at += max(n, 0); err != nil {
			at++ // it is lost, and flightpath hears of that by what the card says that it has sent
		}
	}
	c.out = c.out[:0]
}
