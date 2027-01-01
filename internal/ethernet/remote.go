// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
)

const (
	silence     = 6       // seconds without a word, after which somebody is taken to be gone
	maxLost     = 64      // of those that lost a port, and are remembered
	maxRefused  = 1024    // names that nobody knows, each of which is logged once
	socketSpace = 4 << 20 // bytes, of which the system gives what it allows
)

// What the file of neighbours says of a port on another computer that is not there.
const (
	notYet = "not heard yet"
	silent = "silent"
)

// claim is who has a port. Whoever comes for the first time gets it, as a host that was killed is started anew elsewhere. The
// one that had it before has it again only when the other is silent, so two that live do not take it from each other for ever.
type claim[K comparable] struct {
	holder K
	held   bool
	seen   int64
	lost   map[K]bool // and whether that was told
}

// of says whether k has the port, and whether that is new.
func (c *claim[K]) of(k K, now int64) (has, isNew bool) {
	told, before := c.lost[k]
	switch {
	case c.held && k == c.holder:
		c.seen = now
		return true, false
	case before && now-c.seen <= silence:
		c.lost[k] = true
		return false, !told
	}
	if c.lost == nil || len(c.lost) >= maxLost {
		c.lost = map[K]bool{}
	}
	if delete(c.lost, k); c.held {
		c.lost[c.holder] = false
	}
	c.holder, c.held, c.seen = k, true, now
	return true, true
}

// desk is where the ports of hosts on other computers are joined, all at one socket.
type desk struct {
	log  *slog.Logger
	now  *atomic.Int64 // in seconds
	run  uint64
	send func([]byte, netip.AddrPort)

	mu      sync.Mutex
	ports   map[uint64]*remote
	refused map[string]bool
	other   bool // version was heard, and that was told
}

// remote is a host's port on another computer. It is a conn that is always there, and takes frames for nobody as well.
type remote struct {
	desk   *desk
	name   string
	number uint32 // of the last frame to it, for its one writer
	frames chan []byte
	states int           // places in that which are for states, in one for another part
	seen   *atomic.Int64 // the second of its last datagram, in the same
	over   chan struct{}

	// desk.mu is held.
	claim claim[uint64]
	quiet bool // as was told
	link  bool
	at    netip.AddrPort
	parts tunnel.Frames
}

func newDesk(log *slog.Logger, now *atomic.Int64) *desk {
	return &desk{log: log, now: now, run: newRun(), send: func([]byte, netip.AddrPort) {}, ports: map[uint64]*remote{},
		refused: map[string]bool{}}
}

func (d *desk) open(e fabric.End) conn { return d.port(e, maxWaiting) }

// join is open for another part of the network, which is linked as long as it is there.
func (d *desk) join(e fabric.End, seen *atomic.Int64) conn {
	r := d.port(e, trunkWaiting+trunkStates)
	r.states, r.seen = trunkStates, seen
	r.linked(true)
	return r
}

func (d *desk) port(e fabric.End, waiting int) *remote {
	r := &remote{desk: d, name: e.Enclosure + "/" + e.Port, frames: make(chan []byte, waiting), over: make(chan struct{})}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ports[tunnel.ID(r.name)] = r
	return r
}

func (r *remote) Read(b []byte) (int, error) {
	select {
	case frame := <-r.frames:
		return copy(b, frame), nil
	case <-r.over:
		return 0, net.ErrClosed
	}
}

func (r *remote) Write(frame []byte) (int, error) {
	r.desk.mu.Lock()
	at, there := r.at, r.claim.held && !r.quiet
	r.desk.mu.Unlock()
	if there {
		r.number++
		tunnel.Split(frame, tunnel.ID(r.name), r.desk.run, r.number, func(b []byte) { r.desk.send(b, at) })
	}
	return len(frame), nil
}

func (r *remote) Close() error { close(r.over); return nil }

// missing is what to say of a port that is not there, or "".
func (r *remote) missing() string {
	r.desk.mu.Lock()
	defer r.desk.mu.Unlock()
	switch {
	case !r.claim.held:
		return notYet
	case r.quiet:
		return silent
	}
	return ""
}

// take acts on a datagram, and keeps nothing of its memory.
func (d *desk) take(b []byte, from netip.AddrPort) {
	in, err := tunnel.Parse(b)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		if err == tunnel.ErrVersion && !d.other {
			d.other = true
			d.log.Warn("another version of flightpath sends what this one cannot read: run the same on both computers",
				"from", from)
		}
		return
	}
	r := d.ports[in.Port]
	switch in.Kind {
	case tunnel.Hello:
		d.send(tunnel.SayAnswer(in.Port, d.run, d.greet(r, in, from)), from)
	case tunnel.Part:
		if r == nil || !r.claim.held || r.claim.holder != in.Run {
			return // it is told by its next hello
		}
		r.heard()
		if frame := r.parts.Add(in); frame != nil {
			enqueue(r.frames, frame, r.states)
		}
	}
}

func (d *desk) greet(r *remote, in tunnel.Datagram, from netip.AddrPort) tunnel.Status {
	if r == nil {
		if !d.refused[in.Name] && len(d.refused) < maxRefused {
			d.refused[in.Name] = true
			d.log.Warn("a port of another computer is refused, as no cable ends at it or --remote does not name it",
				"port", in.Name, "from", from)
		}
		return tunnel.Unknown
	}
	has, isNew := r.claim.of(in.Run, d.now.Load())
	switch {
	case !has:
		if isNew {
			d.log.Warn("two have the same port of another computer, and the one that came last keeps it", "port", r.name,
				"from", r.at, "without", from)
		}
		return tunnel.Taken
	case isNew:
		r.parts = tunnel.Frames{}
		r.quiet = false
		d.log.Info("a port of another computer is joined", "port", r.name, "from", from)
	}
	r.heard()
	r.at = from
	return r.status()
}

func (r *remote) status() tunnel.Status {
	if r.link {
		return tunnel.Joined
	}
	return tunnel.Unlinked
}

// linked says whether the port has a link from now on, and tells who has it at once.
func (r *remote) linked(is bool) {
	r.desk.mu.Lock()
	defer r.desk.mu.Unlock()
	if r.link == is {
		return
	}
	if r.link = is; r.claim.held {
		r.desk.send(tunnel.SayAnswer(tunnel.ID(r.name), r.desk.run, r.status()), r.at)
	}
}

func (r *remote) heard() {
	r.claim.seen = r.desk.now.Load()
	if r.seen != nil {
		r.seen.Store(r.claim.seen)
	}
	if r.quiet {
		r.quiet = false
		r.desk.log.Info("a port of another computer is heard again", "port", r.name)
	}
}

// look is each second.
func (d *desk) look() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, r := range d.ports {
		if r.claim.held && !r.quiet && d.now.Load()-r.claim.seen > silence {
			r.quiet = true
			d.log.Warn("a port of another computer is silent", "port", r.name, "from", r.at)
		}
	}
}

func listenUDP(ctx context.Context, address string) (*net.UDPConn, error) {
	l, err := new(net.ListenConfig).ListenPacket(ctx, "udp", address)
	if err != nil {
		return nil, err
	}
	c := l.(*net.UDPConn)
	c.SetReadBuffer(socketSpace)  //nolint:errcheck // it works with less
	c.SetWriteBuffer(socketSpace) //nolint:errcheck // the same
	return c, nil
}

// unmapped is an address of IPv4 as such, which a socket for both has as one of IPv6.
func unmapped(at netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(at.Addr().Unmap(), at.Port())
}

// listen has the desk send by a socket.
func (d *desk) listen(c *net.UDPConn) {
	d.send = func(b []byte, to netip.AddrPort) {
		c.WriteToUDPAddrPort(b, to) //nolint:errcheck // a datagram may be lost
	}
}

// serve takes what comes until the socket is closed.
func (d *desk) serve(c *net.UDPConn) {
	b := make([]byte, tunnel.MaxSize+1)
	for {
		n, from, err := c.ReadFromUDPAddrPort(b)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err == nil {
			d.take(b[:n], unmapped(from))
		}
	}
}

// plain is a host's port at a UDP socket of its own, with a frame each datagram and nothing else, as QEMU has it. What is longer
// than the network takes goes in fragments of IP.
type plain struct {
	*net.UDPConn
	name string
	log  *slog.Logger
	now  *atomic.Int64

	mu    sync.Mutex
	claim claim[netip.AddrPort]
}

func (f *Fabric) openPlain(e fabric.End, address string) (conn, error) {
	c, err := listenUDP(context.Background(), address)
	if err != nil {
		return nil, err
	}
	return &plain{UDPConn: c, name: e.Enclosure + "/" + e.Port, log: f.log, now: &f.real}, nil
}

func (p *plain) Read(b []byte) (int, error) {
	for {
		n, from, err := p.ReadFromUDPAddrPort(b)
		if err != nil {
			return 0, err
		}
		if n >= header && p.from(unmapped(from)) {
			return n, nil
		}
	}
}

// from says whether who sent something has the port.
func (p *plain) from(at netip.AddrPort) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.claim.holder
	has, isNew := p.claim.of(at, p.now.Load())
	switch {
	case has && isNew:
		p.log.Info("a port of another computer is joined", "port", p.name, "from", at)
	case isNew:
		p.log.Warn("two have the same port of another computer, and the one that came last keeps it", "port", p.name,
			"from", was, "without", at)
	}
	return has
}

func (p *plain) Write(frame []byte) (int, error) {
	p.mu.Lock()
	to, there := p.claim.holder, p.claim.held
	p.mu.Unlock()
	if !there {
		return len(frame), nil
	}
	return p.WriteToUDPAddrPort(frame, to)
}

// ParseRemote takes "host-%n/eth%c", the ports of hosts on other computers.
func ParseRemote(text string) (Pattern, error) {
	if strings.Contains(text, "=") || !strings.Contains(text, "/") {
		return Pattern{}, fmt.Errorf("%q is not ENCLOSURE/PORT", text)
	}
	return ParsePattern(text + "=remote")
}
