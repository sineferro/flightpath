// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
	"github.com/sineferro/flightpath/internal/held"
)

const (
	maxPast  = 8               // runs of flightpath that are over and remembered
	dialTime = 2 * time.Second // for the name of flightpath's address

	answers  = "flightpath answers"
	noAnswer = "flightpath is silent"
)

// newRun is a number that no other run of a program has.
func newRun() uint64 {
	var b [8]byte
	rand.Read(b[:]) //nolint:errcheck // it never fails
	return binary.BigEndian.Uint64(b[:])
}

// Port is a host's port on this computer, and the tap or the sockets that its frames come from.
type Port struct {
	At           fabric.End
	Tap, Sockets string // one of them
}

// ParsePort takes "host-1/eth0=tap1".
func ParsePort(text string) (at fabric.End, name string, err error) {
	port, name, _ := strings.Cut(text, "=")
	enclosure, port, _ := strings.Cut(port, "/")
	switch {
	case enclosure == "" || port == "" || name == "":
		return at, "", fmt.Errorf("%q is not ENCLOSURE/PORT=NAME", text)
	case Letters.MatchString(text):
		return at, "", fmt.Errorf("%q has a letter after a %%, and only one port can be named here", text)
	case len(enclosure)+1+len(port) > tunnel.MaxName:
		return at, "", fmt.Errorf("the name of a port has %d bytes at most", tunnel.MaxName)
	}
	return fabric.End{Enclosure: enclosure, Port: port}, name, nil
}

// Carrier carries the frames of hosts' ports on this computer to a Fabric on another, and back.
type Carrier struct {
	log     *slog.Logger
	run     uint64
	dial    func(context.Context) (net.Conn, error)
	ports   []*carried
	known   map[uint64]*carried // by the ID
	group   *held.Group
	news    chan struct{} // of the status of a port
	seconds int64         // since the beginning, for Serve alone
	dialed  int64         // the same

	mu    sync.Mutex
	conn  net.Conn // to flightpath, nil while there is none
	heard bool     // flightpath, since the last second
	last  int64    // when it was
	told  string   // of flightpath, the last time
	other bool     // version was heard, and that was told
}

// carried is a port of a Carrier.
type carried struct {
	name    string
	open    func() (conn, error)
	inside  bool   // it is a part of this program, and always there
	seen    func() // of one that is, for each word of flightpath
	problem string // that was told, while the port is to be open and cannot be
	told    tunnel.Status

	// Carrier.mu is held.
	number uint32 // of the last frame. The reader of a port that was closed may still count as that of the next does
	wire   *wire  // nil while the port has no link, or is not to be had
	status tunnel.Status
	by     uint64   // the run of flightpath that has it
	past   []uint64 // those before, whose datagrams may still come
	parts  tunnel.Frames
}

// CanDial says whether a text has the form of where a Carrier can send to: a host, and a port that is not 0. Nothing is looked
// up but the name of the port.
func CanDial(ctx context.Context, to string) bool {
	host, port, err := net.SplitHostPort(to)
	if err != nil || host == "" {
		return false
	}
	n, err := net.DefaultResolver.LookupPort(ctx, "udp", port)
	return err == nil && n != 0
}

// NewCarrier is one that Serve runs. To is the host and the port where the Fabric listens. The name of a host is looked up again
// when nothing answers.
func NewCarrier(to string, ports []Port, log *slog.Logger) (*Carrier, error) {
	c := &Carrier{log: log, run: newRun(), known: map[uint64]*carried{}, news: make(chan struct{}, 1)}
	c.dial = func(ctx context.Context) (net.Conn, error) {
		conn, err := (&net.Dialer{Timeout: dialTime}).DialContext(ctx, "udp", to)
		if udp, ok := conn.(*net.UDPConn); ok {
			udp.SetReadBuffer(socketSpace)  //nolint:errcheck // it works with less
			udp.SetWriteBuffer(socketSpace) //nolint:errcheck // the same
		}
		return conn, err
	}
	for _, p := range ports {
		name := p.At.Enclosure + "/" + p.At.Port
		if c.known[tunnel.ID(name)] != nil {
			return nil, fmt.Errorf("%s is there twice", name)
		}
		open := func() (conn, error) { return openTap(p.Tap) }
		if p.Tap == "" {
			open = func() (conn, error) { return openSockets(p.Sockets) }
		}
		one := &carried{name: name, open: open}
		c.ports, c.known[tunnel.ID(name)] = append(c.ports, one), one
	}
	return c, nil
}

// carry has it carry what is no port of a host, but frames of this program of any length that the tunnel has.
func (c *Carrier) carry(at fabric.End, seen func(), open func() (conn, error)) {
	p := &carried{name: at.Enclosure + "/" + at.Port, open: open, seen: seen, inside: true}
	c.ports, c.known[tunnel.ID(p.name)] = append(c.ports, p), p
}

// Serve carries frames until ctx ends. Began is called once, when all ports are seen to be there. One that is not to be had by
// then is an error. A port is open while flightpath says that it has a link, by which its card sees that. One that ends is
// logged, and opened again when it can be. Flightpath may be there or not at any time.
func (c *Carrier) Serve(ctx context.Context, began func()) error {
	c.group, ctx = held.New(ctx)
	defer c.group.End()
	defer func() {
		c.mu.Lock()
		if c.conn != nil {
			c.conn.Close()
		}
		for _, p := range c.ports {
			if p.wire != nil {
				p.wire.end()
			}
			p.wire = nil
		}
		c.mu.Unlock()
		c.group.Wait()
	}()
	var missing []error
	for _, p := range c.ports {
		if p.inside {
			continue
		}
		if local, err := p.open(); err != nil {
			missing = append(missing, fmt.Errorf("%s: %w", p.name, err))
		} else {
			local.Close()
		}
	}
	if err := errors.Join(missing...); err != nil {
		return err
	}
	began()
	c.look(ctx)
	for second := time.Tick(time.Second); ; {
		select {
		case <-second:
			c.seconds++
			c.look(ctx)
		case <-c.news:
			quiet, _ := c.listen()
			c.follow(quiet)
		case <-ctx.Done():
			return c.group.Err()
		}
	}
}

// join opens a port that is not.
func (c *Carrier) join(p *carried) error {
	local, err := p.open()
	if err != nil {
		return err
	}
	of := newWire
	if p.inside {
		of = newTrunkWire
	}
	w := of(local, c.group)
	c.mu.Lock()
	p.wire = w
	c.mu.Unlock()
	c.group.Go(func() { c.read(p, w) })
	return nil
}

// read takes the frames of a port until there are no more.
func (c *Carrier) read(p *carried, w *wire) {
	b := make([]byte, maxFrame+1) // a longer frame is cut to that, which the Fabric does not take
	if p.inside {
		b = make([]byte, tunnel.MaxFrame)
	}
	for {
		n, err := w.Read(b)
		if err != nil {
			c.leave(p, w, err)
			return
		}
		c.mu.Lock()
		p.number++
		to, joined, number := c.conn, p.status == tunnel.Joined, p.number
		c.mu.Unlock()
		if joined && to != nil {
			tunnel.Split(b[:n], tunnel.ID(p.name), c.run, number, func(b []byte) {
				to.Write(b) //nolint:errcheck // a datagram may be lost
			})
		}
	}
}

func (c *Carrier) leave(p *carried, w *wire, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.wire == w {
		p.wire = nil
		w.end()
		c.log.Error("no more frames come from a host's port", "port", p.name, "error", err)
	}
}

func (c *Carrier) listen() (quiet bool, to net.Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.heard {
		c.heard, c.last = false, c.seconds
	}
	if quiet = c.seconds-c.last > silence; quiet && c.told != noAnswer {
		c.told = noAnswer
		c.log.Warn(noAnswer)
	}
	return quiet, c.conn
}

// look is each second.
func (c *Carrier) look(ctx context.Context) {
	quiet, to := c.listen()
	if to == nil || quiet && c.seconds-c.dialed > silence { // its name may lead to another address by now
		if c.redial(ctx); c.conn == nil {
			return
		}
	}
	c.follow(quiet)
	c.mu.Lock()
	to = c.conn
	c.mu.Unlock()
	for _, p := range c.ports {
		if p.problem == "" { // else flightpath can tell that it is silent
			to.Write(tunnel.SayHello(p.name, c.run)) //nolint:errcheck // there is another in a second
		}
	}
}

// follow opens the ports that have a link, and closes the others.
func (c *Carrier) follow(quiet bool) {
	for _, p := range c.ports {
		problem := ""
		// One that cannot be opened says no hello, so flightpath may be quiet for that alone.
		if c.linked(p, quiet && p.problem == "") {
			if err := c.join(p); err != nil {
				problem = err.Error()
			}
			if problem != "" && problem != p.problem {
				c.log.Error("a host's port cannot be opened", "port", p.name, "error", problem)
			}
		}
		if p.problem = problem; problem == "" { // only now, as whoever reads that a port is joined may send at once
			c.tell(p)
		}
	}
}

// linked says whether a port is to be opened. One that has no link it closes.
func (c *Carrier) linked(p *carried, quiet bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	link := p.status == tunnel.Joined && !quiet
	if !link && p.wire != nil {
		p.wire.end()
		p.wire = nil
	}
	return link && p.wire == nil
}

func (c *Carrier) redial(ctx context.Context) {
	conn, err := c.dial(ctx)
	if err != nil {
		if c.seconds%30 == 0 && ctx.Err() == nil {
			c.log.Error("flightpath cannot be reached", "error", err)
		}
		return
	}
	c.dialed = c.seconds
	c.mu.Lock()
	if c.conn != nil {
		c.conn.Close()
	}
	c.conn = conn
	c.mu.Unlock()
	c.group.Go(func() {
		b := make([]byte, tunnel.MaxSize+1)
		for {
			n, err := conn.Read(b)
			if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
				return
			}
			if err == nil { // else nobody listens there yet
				c.take(b[:n])
			}
		}
	})
}

// take acts on a datagram of flightpath's, and keeps nothing of its memory.
func (c *Carrier) take(b []byte) {
	in, err := tunnel.Parse(b)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if err == tunnel.ErrVersion && !c.other {
			c.other = true
			c.log.Warn("another version of flightpath sends what this one cannot read: run the same on both computers")
		}
		return
	}
	p := c.known[in.Port]
	switch {
	case p == nil || slices.Contains(p.past, in.Run):
	case in.Kind == tunnel.Answer:
		if c.heard = true; c.told != answers {
			c.told = answers
			c.log.Info(answers)
		}
		if p.by != in.Run {
			if p.past = append(p.past, p.by); len(p.past) > maxPast {
				p.past = p.past[1:]
			}
			p.by, p.parts = in.Run, tunnel.Frames{}
		}
		if p.inside && in.Status == tunnel.Joined {
			p.seen()
		}
		if p.status != in.Status {
			p.status = in.Status
			select {
			case c.news <- struct{}{}:
			default:
			}
		}
	case in.Kind == tunnel.Part && p.by == in.Run && p.wire != nil:
		if c.heard = true; p.inside {
			p.seen()
		}
		if frame := p.parts.Add(in); frame != nil {
			p.wire.send(frame)
		}
	}
}

func (c *Carrier) tell(p *carried) {
	c.mu.Lock()
	is, was := p.status, p.told
	c.mu.Unlock()
	if p.told = is; is == was {
		return
	}
	switch is {
	case tunnel.Joined, tunnel.Unlinked:
		if was != tunnel.Joined && was != tunnel.Unlinked {
			c.log.Info("a port is joined", "port", p.name)
		}
	case tunnel.Unknown:
		c.log.Warn("flightpath refuses a port, as no cable ends at it or --remote does not name it", "port", p.name)
	case tunnel.Taken:
		c.log.Warn("flightpath refuses a port, as another that came later has it", "port", p.name)
	}
}
