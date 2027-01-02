// SPDX-License-Identifier: Apache-2.0

// Package ethernet is the switches of a simulated site: it passes the frames of the hosts over the site's cables as they are,
// and speaks LLDP at each port of a switch. It knows no product.
package ethernet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sineferro/libhootl/files/dirlock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

var errNoCables = errors.New("no cable of the site ends at a host's port that --tap, --sockets, --udp or --remote names")

const retryEvery = 10 // seconds, with a host's port that is not to be had

// Devices are enclosures whose ports lead to programs that the caller runs. All its methods may be called at once.
type Devices interface {
	Has(enclosure string) bool
	// Open gives a port its link and its frames. Close of what it gives takes the link, and ends a Read that waits.
	Open(fabric.End) (io.ReadWriteCloser, error)
	// Dark is why no port of an enclosure has a carrier, and "" for one that has.
	Dark(enclosure string) string
	Changed() <-chan struct{} // has one where Dark says something else
}

// Config is what a Fabric needs to know beside the site.
type Config struct {
	Dir string // of one Fabric at a time
	// The hosts' ports, and what the frames of each come from. The first that names a port counts. One of these is open only
	// while it has a link, by which a card can see that.
	Taps, Sockets []Pattern
	UDP           []Pattern    // more of them, each at an address of its own for bare frames
	Remote        []Pattern    // more of them, which a Carrier has on another computer
	Listen        string       // where Carriers come to, "" for nowhere
	Uplink        Uplink       // none without a tap
	Seed          uint64       // of the frames that are lost
	Clock         fabric.Clock // of LLDP and of how long an address is known, nil for the real one

	// SwitchPort says whether a port is a switch's and the fabric's, nil for by the names of package cabling.
	SwitchPort func(fabric.End) bool
	Split      *Split // the part that this is of a network, nil for the whole
	// Devices are nil for none, and are for a whole network alone. Their ports are to the switches as those of hosts, whatever
	// their names.
	Devices Devices

	Trouble func(error)          // is told what is missing after the beginning, and nil once nothing is. It may be nil
	Faulty  func([]fabric.Fault) // is told all faults when they are others. It may be nil
	// Cut is told why cables have no carrier that are up, by an end of each, when that is another: trunks at this end of a part,
	// and cables of devices that are dark. It may be nil.
	Cut func(map[fabric.End]string)
}

// Fabric is a site's Ethernet.
type Fabric struct {
	Config
	log     *slog.Logger
	desk    *desk
	open    func(fabric.End) (conn, error)
	now     atomic.Pointer[topology]
	seconds atomic.Int64 // of the site, since the beginning
	real    atomic.Int64 // seconds too, of this computer
	group   *held.Group
	asked   chan func()                          // as only Serve changes these
	ended   chan struct{}                        // a wire has, and Serve has not looked yet
	stopped atomic.Pointer[map[string]struct{}]  // the switches that pass nothing on
	last    atomic.Pointer[map[string]Neighbour] // that were heard, once Serve is over

	// These are Serve's alone.
	began   bool                 // what is missing at the beginning is known
	wires   map[fabric.End]*wire // of the hosts' ports that are open
	written []byte               // the file of neighbours
	up      []fabric.Link        // the cables of this part that are
	ownUp   map[fabric.End]bool  // those between switches, by A
	unnamed string               // ports of the fabric's cables that nothing in Config names
	// switches are those with power, at the end of a cable of the fabric.
	switches map[string]bool
	apart    map[string]island     // the switches by what joins them, nil without devices
	dark     map[fabric.End]string // what Cut was last told of devices

	// These are of a network that is split.
	peers   map[string]*peer
	away    map[string]*line                        // by the switches of other parts
	edges   atomic.Pointer[[]*line]                 // those of away that have hosts
	cut     atomic.Pointer[map[fabric.End]string]   // why a trunk of this end has no carrier, where that is for the other end
	stirred chan struct{}                           // has one where the others are to be told of this part
	dial    func(context.Context) (net.Conn, error) // of a test, nil for the network

	mu         sync.RWMutex
	stations   map[heardAt]station
	neighbours map[fabric.End]heard
}

// heard is a neighbour by the line that it was heard over.
type heard struct {
	Neighbour
	by    *line
	until int64
}

var cabledSwitch = regexp.MustCompile(`^swp\d+$`)

// CabledSwitch says whether a port is a switch's by the names of package cabling.
func CabledSwitch(e fabric.End) bool { return cabledSwitch.MatchString(e.Port) }

// New is a fabric that Serve runs once.
func New(c Config, log *slog.Logger) *Fabric {
	f := &Fabric{Config: c, log: log, wires: map[fabric.End]*wire{}, stations: map[heardAt]station{},
		neighbours: map[fabric.End]heard{}, asked: make(chan func()), ended: make(chan struct{}, 1),
		peers: map[string]*peer{}, away: map[string]*line{}, stirred: make(chan struct{}, 1)}
	f.stopped.Store(&map[string]struct{}{})
	if f.Clock == nil {
		f.Clock = fabric.Real{}
	}
	if f.SwitchPort == nil {
		f.SwitchPort = CabledSwitch
	}
	f.split()
	f.group, _ = held.New(context.Background()) // until Serve has one of its own
	f.open = f.connect
	f.desk = newDesk(log, &f.real)
	f.now.Store(&topology{ways: newWays(nil, nil)})
	return f
}

// Fail makes a SwitchStop, until Mend or until the switch loses its power. It waits for Serve.
func (f *Fabric) Fail(ctx context.Context, fault fabric.Fault) error { return f.set(ctx, fault, true) }

// Mend undoes it.
func (f *Fabric) Mend(ctx context.Context, fault fabric.Fault) error { return f.set(ctx, fault, false) }

func (f *Fabric) set(ctx context.Context, fault fabric.Fault, on bool) error {
	if fault.Kind != fabric.SwitchStop {
		return fabric.ErrKind
	}
	return f.ask(ctx, func() error {
		if on && !f.switches[fault.Of] {
			return fabric.ErrNoSwitch
		}
		f.stop(func(stopped map[string]struct{}) {
			if delete(stopped, fault.Of); on {
				stopped[fault.Of] = struct{}{}
			}
		})
		return nil
	})
}

// Settle waits until the cables are as the source has them at the call, or later. It waits for Serve.
func (f *Fabric) Settle(ctx context.Context) error { return f.ask(ctx, func() error { return nil }) }

// ask has Serve do it, on the cables of now.
func (f *Fabric) ask(ctx context.Context, do func() error) error {
	done := make(chan error, 1)
	select {
	case f.asked <- func() { done <- do() }:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stop has the switches that stand be others.
func (f *Fabric) stop(change func(map[string]struct{})) {
	was := *f.stopped.Load()
	next := maps.Clone(was)
	if change(next); maps.Equal(was, next) {
		return
	}
	f.stopped.Store(&next)
	if f.Faulty != nil {
		var faults []fabric.Fault
		for _, name := range slices.Sorted(maps.Keys(next)) {
			faults = append(faults, fabric.Fault{Kind: fabric.SwitchStop, Of: name})
		}
		f.Faulty(faults)
	}
}

// Neighbours is the file of what each switch hears by LLDP, by the switch's port.
func (f *Fabric) Neighbours() string { return filepath.Join(f.Dir, "neighbours.json") }

// Serve passes frames until ctx ends. Began is called once, when the cables are as the site has them. What is missing by then
// is an error, and later it is logged, and the rest goes on. A port on another computer is not missing. Began is given where
// Carriers come to.
func (f *Fabric) Serve(ctx context.Context, src fabric.Source, began func(listen string)) error {
	lock, err := f.lock()
	if err != nil {
		return err
	}
	defer lock.Close()
	f.group, ctx = held.New(ctx)
	defer f.group.End()
	defer func() {
		heard := f.Heard()
		f.last.Store(&heard)
		if err := f.write(); err != nil {
			f.log.Error("the file of neighbours is not as it was at the end", "error", err)
		}
		f.lay(nil)
		for _, w := range f.wires {
			w.end()
		}
		f.group.Wait()
	}()
	var socket *net.UDPConn
	at := ""
	if f.Listen != "" {
		if socket, err = listenUDP(ctx, f.Listen); err != nil {
			return err
		}
		defer socket.Close()
		f.desk.listen(socket)
		at = socket.LocalAddr().String()
	}
	var devices <-chan struct{}
	if f.Devices != nil {
		devices = f.Devices.Changed()
	}
	state, changed := src.State()
	missing := f.follow(state)
	f.began = true
	if err := errors.Join(missing, f.write()); err != nil {
		return err
	}
	if err := f.join(ctx); err != nil {
		return err
	}
	if socket != nil { // only now, as before that every port is unknown
		f.group.Go(func() { f.desk.serve(socket) })
	}
	began(at)
	said, due := "", f.Clock.Now().Add(time.Second)
	second := f.Clock.After(time.Second)
	for realSecond := time.Tick(time.Second); ; {
		select {
		case <-changed:
			state, changed = src.State()
			missing = f.follow(state)
		case <-devices:
			missing = f.follow(state)
		case <-second:
			due = due.Add(time.Second)
			now := f.Clock.Now()
			// A parent may have set the time elsewhere.
			if wait := due.Sub(now); wait > time.Second || wait < -behindMost {
				due = now.Add(time.Second)
			}
			second = f.Clock.After(due.Sub(now))
			f.tick()
		case <-f.ended:
		case <-f.stirred:
			f.tellParts(true)
		case <-realSecond:
			f.realTick()
			f.watch()
			if missing != nil && f.real.Load()%retryEvery == 0 {
				missing = f.follow(state)
			}
		case asks := <-f.asked:
			was := state
			// It is on the cables of now, which are mostly followed already.
			state, changed = src.State()
			if !slices.Equal(state.Links, was.Links) || !maps.Equal(state.Enclosures, was.Enclosures) {
				missing = f.follow(state)
			}
			asks()
		case <-ctx.Done():
			return f.group.Err()
		}
		text, err := "", errors.Join(missing, f.silenced(), f.write())
		if err != nil {
			text = err.Error()
		}
		if text != said {
			if text != "" {
				f.log.Error("a part of the Ethernet is missing", "error", text)
			}
			if f.Trouble != nil {
				f.Trouble(err)
			}
		}
		said = text
	}
}

// silenced is an error for each host's port that is open and gives no more frames.
func (f *Fabric) silenced() error {
	var ended []error
	for e, w := range f.wires {
		if err := w.ended.Load(); err != nil {
			ended = append(ended, fmt.Errorf("%s/%s gives no more frames: %w", e.Enclosure, e.Port, *err))
		}
	}
	slices.SortFunc(ended, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) }) // the same text each time
	return errors.Join(ended...)
}

func (f *Fabric) lock() (*dirlock.Held, error) {
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return nil, err
	}
	dir, err := dirlock.Lock(f.Dir)
	if errors.Is(err, dirlock.ErrHeld) {
		err = fmt.Errorf("another process has the directory %s: stop it, or give another directory", f.Dir)
	}
	return dir, err
}

// follow makes the cables what the site has. A host's port that is not to be had is left out, and an error: with a
// link at any time, and at the beginning without one too.
func (f *Fabric) follow(state fabric.State) error {
	f.stop(func(stopped map[string]struct{}) {
		maps.DeleteFunc(stopped, func(name string, _ struct{}) bool { return !state.Enclosures[name].Powered })
	})
	cables, err := f.cables(state.Links)
	if err != nil {
		f.lay(nil)
		return err
	}
	var missing []error
	if u := f.Uplink; u.Tap != "" {
		at, there := state.Enclosures[u.At.Enclosure]
		if !there {
			missing = append(missing, fmt.Errorf("the uplink is at %s, and no cable of the site ends there", u.At.Enclosure))
		}
		taken := slices.ContainsFunc(cables, func(c fabric.Link) bool { return c.Up && (c.A == u.At || c.B == u.At) })
		if taken {
			missing = append(missing, fmt.Errorf("the uplink is at %s/%s, and a cable of the site is in that port",
				u.At.Enclosure, u.At.Port))
		}
		cables = append(cables, fabric.Link{A: u.outside(), B: u.At, Up: at.Powered && !taken})
	}
	f.apart = f.islands(cables)
	var up []fabric.Link
	dark := map[fabric.End]string{}
	unnamed := ""
	f.switches = map[string]bool{}
	for _, c := range cables {
		in := c.Up
		for _, e := range []fabric.End{c.A, c.B} {
			switch {
			case f.isHost(e):
			case e != f.Uplink.At && !f.SwitchPort(e):
				unnamed += " " + e.Enclosure + "/" + e.Port
				in = false
			case state.Enclosures[e.Enclosure].Powered && !f.Split.foreign(e.Enclosure):
				f.switches[e.Enclosure] = true
			}
		}
		if in {
			if end, why := f.darkEnd(c); why != "" {
				dark[end], in = why, false
			}
		}
		for _, e := range []fabric.End{c.A, c.B} {
			link := in || !f.showsLink(e)
			if !f.isHost(e) || f.wires[e] != nil || !link && f.began {
				continue
			}
			conn, err := f.open(e)
			if err != nil {
				missing = append(missing, fmt.Errorf("%s/%s: %w", e.Enclosure, e.Port, err))
				in = false
				continue
			}
			if !link { // it is there for when the cable is in, which is all that the beginning asks
				conn.Close()
				continue
			}
			f.connected(e, conn)
		}
		if in {
			up = append(up, c)
		}
	}
	if unnamed != f.unnamed && unnamed != "" {
		f.log.Warn("nothing goes over the cables of ports that are neither a host's nor a switch's by what was given",
			"ports", unnamed[1:])
	}
	f.unnamed = unnamed
	f.lay(up)
	if !maps.Equal(f.dark, dark) {
		f.dark = dark
		if f.Cut != nil {
			f.Cut(dark)
		}
	}
	return errors.Join(missing...)
}

// darkEnd is an end of a cable that is a device's without a carrier, and why, "" where there is none.
func (c *Config) darkEnd(l fabric.Link) (fabric.End, string) {
	for _, e := range []fabric.End{l.A, l.B} {
		if c.Devices != nil && c.Devices.Has(e.Enclosure) {
			if why := c.Devices.Dark(e.Enclosure); why != "" {
				return e, why
			}
		}
	}
	return fabric.End{}, ""
}

// lay makes the cables these, closes the hosts' ports that have none, and tells the neighbours at those that are new.
func (f *Fabric) lay(up []fabric.Link) {
	f.up = up
	old, cables := f.now.Load(), f.joined(up)
	t, added := f.newTopology(old, cables)
	for _, c := range cables {
		for _, e := range []fabric.End{c.A, c.B} {
			if l := t.lines[e]; l != nil && !l.far {
				f.impair(l, c.Loss, c.Delay)
			}
		}
	}
	f.now.Store(t)
	for end, l := range old.lines {
		if t.lines[end] != l {
			f.impair(l, 0, 0)
		}
	}
	for e, w := range f.wires {
		if r, ok := w.conn.(*remote); ok {
			r.linked(t.lines[e] != nil)
		} else if t.lines[e] == nil && f.showsLink(e) {
			w.end()
			delete(f.wires, e)
		}
	}
	f.forget()
	f.tellParts(false) // before LLDP, or the other end would not have the trunk yet
	for _, l := range added {
		f.announce(l)
	}
}

// realTick is each second of this computer, for what guards it, and for others that tell time by theirs.
func (f *Fabric) realTick() {
	f.real.Add(1)
	f.desk.look()
	for _, l := range f.now.Load().lines {
		l.flooded.Store(0)
		l.spanned.Store(0)
	}
	for _, p := range f.peers {
		p.flooded.Store(0)
	}
}

// tick is each second of the site.
func (f *Fabric) tick() {
	now := f.seconds.Add(1)
	f.forget()
	for _, l := range f.now.Load().lines {
		if age := now - l.since.Load(); age < lldpFast || age%lldpEvery == 0 {
			f.tell(l)
		}
	}
}

// forget drops what was learned by a cable that is out, or too long ago.
func (f *Fabric) forget() {
	now, t := f.seconds.Load(), f.now.Load()
	f.mu.Lock()
	defer f.mu.Unlock()
	for address, s := range f.stations {
		gone := t.lines[s.at.from] != s.at || address.in != t.apart[s.at.from.Enclosure]
		if s.at.away {
			_, leads := t.number[s.at.from.Enclosure]
			gone = !leads
		}
		if gone || now-s.seen > stationLife {
			s.at.stations--
			delete(f.stations, address)
		}
	}
	for port, n := range f.neighbours {
		if t.lines[n.by.from] != n.by || now >= n.until {
			delete(f.neighbours, port)
		}
	}
}

// announce tells the other end of a line at once, and a few times again.
func (f *Fabric) announce(l *line) {
	l.since.Store(f.seconds.Load())
	f.tell(l)
}

func (f *Fabric) tell(l *line) {
	if l.switched && !l.far {
		f.cross(l, announcement(l.from, l.to), trip{})
	}
}

// hear is a frame for the switch itself. A neighbour that is new is told at once, as 802.1AB has it.
func (f *Fabric) hear(l *line, frame []byte) {
	n, hold, err := readLLDP(frame[header:])
	if err != nil {
		return
	}
	if back := f.now.Load().lines[l.to]; f.isNew(l, n, hold) && back != nil {
		f.announce(back)
	}
}

func (f *Fabric) isNew(l *line, n Neighbour, hold int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, known := f.neighbours[l.to]
	f.neighbours[l.to] = heard{n, l, f.seconds.Load() + hold}
	return !known
}

// Heard is what each switch hears by LLDP now, by the switch's port, and once Serve is over what it heard last. The file of
// Neighbours has the same.
func (f *Fabric) Heard() map[string]Neighbour {
	if last := f.last.Load(); last != nil {
		return maps.Clone(*last)
	}
	all := map[string]Neighbour{}
	f.mu.RLock()
	for port, n := range f.neighbours {
		all[port.Enclosure+"/"+port.Port] = n.Neighbour
	}
	f.mu.RUnlock()
	for _, l := range f.now.Load().edges {
		if r, ok := l.host.conn.(*remote); ok {
			if port, missing := l.from.Enclosure+"/"+l.from.Port, r.missing(); missing != "" {
				n := all[port]
				n.Remote = missing
				all[port] = n
			}
		}
	}
	for end, why := range *f.cut.Load() {
		port := end.Enclosure + "/" + end.Port
		n := all[port]
		n.Remote = why
		all[port] = n
	}
	return all
}

// write brings the file up to date.
func (f *Fabric) write() error {
	b, err := json.MarshalIndent(f.Heard(), "", "  ")
	if err != nil || bytes.Equal(b, f.written) {
		return err
	}
	if err := os.WriteFile(f.Neighbours()+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(f.Neighbours()+".new", f.Neighbours()); err != nil {
		return err
	}
	f.written = b
	return nil
}
