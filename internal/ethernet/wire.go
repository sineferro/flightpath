// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

const (
	maxWaiting = 512 // frames for a host that does not take them. More are lost
	maxPath    = 103 // of a unix socket, on every system

	// pairSpace is the bytes of a unix socket's buffers. macOS sends nothing longer than the buffer, which has 2 KiB if nobody
	// asks. FreeBSD 14 allows less than 2 MiB, and gives nothing of what is more.
	pairSpace = 1 << 20
)

// conn gives and takes one frame at a time.
type conn = io.ReadWriteCloser

// wire is a host's end of its port.
type wire struct {
	conn
	out    chan []byte
	states int // places in that which are for states of another part
	over   chan struct{}
	ended  atomic.Pointer[error] // why no more frames come, nil while they do
}

func (f *Fabric) connected(e fabric.End, c conn) {
	w := newWire(c, f.group)
	f.wires[e] = w
	f.group.Go(func() { f.read(e, w) })
}

func newWire(c conn, group *held.Group) *wire { return wireOf(c, maxWaiting, 0, group) }

// newTrunkWire is for what another part says.
func newTrunkWire(c conn, group *held.Group) *wire {
	return wireOf(c, trunkWaiting, trunkStates, group)
}

func wireOf(c conn, waiting, states int, group *held.Group) *wire {
	w := &wire{conn: c, out: make(chan []byte, waiting+states), states: states, over: make(chan struct{})}
	group.Go(func() {
		for {
			select {
			case frame := <-w.out:
				w.Write(frame) //nolint:errcheck // the host may be away, as one that is off
			case <-w.over:
				return
			}
		}
	})
	return w
}

func (w *wire) end() {
	close(w.over)
	w.Close()
}

func (w *wire) send(frame []byte) { enqueue(w.out, frame, w.states) }

// enqueue has a frame wait, or loses it where there is no room. So many places are for states of another part alone. One calls
// it at a time where there are such.
func enqueue(to chan<- []byte, frame []byte, states int) {
	if states > 0 && frame[0] != sayState && len(to) >= cap(to)-states {
		return
	}
	select {
	case to <- frame:
	default:
	}
}

// connect opens what the patterns say of a host's port.
func (f *Fabric) connect(e fabric.End) (conn, error) {
	if f.Devices != nil && f.Devices.Has(e.Enclosure) {
		return f.Devices.Open(e)
	}
	if e == f.Uplink.outside() {
		return openTap(f.Uplink.Tap)
	}
	for _, p := range f.Taps {
		if name := p.of(e); name != "" {
			return openTap(name)
		}
	}
	for _, p := range f.Sockets {
		if path := p.of(e); path != "" {
			return openSockets(path)
		}
	}
	for _, p := range f.UDP {
		if address := p.of(e); address != "" {
			return f.openPlain(e, address)
		}
	}
	if slices.ContainsFunc(f.Remote, func(p Pattern) bool { return p.of(e) != "" }) {
		return f.desk.open(e), nil
	}
	return nil, errNoCables
}

// showsLink says whether a card can see if a host's port is open, and takes that for its link: a tap has a carrier while it is,
// nobody connects to a socket that is not there, and a device is told. Any other port stays open, or its host would have to
// come anew.
func (c *Config) showsLink(e fabric.End) bool {
	return e == c.Uplink.outside() || c.Devices != nil && c.Devices.Has(e.Enclosure) ||
		slices.ContainsFunc(slices.Concat(c.Taps, c.Sockets), func(p Pattern) bool { return p.of(e) != "" })
}

// sockets are a pair of datagram sockets, a frame each datagram: path.sw is the switch's, and path.vm the host's.
type sockets struct {
	*net.UnixConn
	path string
	vm   *net.UnixAddr
}

func openSockets(path string) (conn, error) {
	s := &sockets{path: path + ".sw", vm: &net.UnixAddr{Name: path + ".vm", Net: "unixgram"}}
	if len(s.path) > maxPath {
		return nil, fmt.Errorf("the path of a socket has %d bytes at most, and this has %d: %s", maxPath, len(s.path), s.path)
	}
	own := &net.UnixAddr{Name: s.path, Net: "unixgram"}
	if other, err := net.DialUnix("unixgram", nil, own); err == nil {
		other.Close()
		return nil, fmt.Errorf("another process has the socket %s: stop it, or give another path", s.path)
	}
	if info, err := os.Lstat(s.path); err == nil && info.Mode().Type() == os.ModeSocket {
		os.Remove(s.path) // it was left by a process that was killed
	}
	var err error
	if s.UnixConn, err = net.ListenUnixgram("unixgram", own); err != nil {
		return nil, err
	}
	s.SetReadBuffer(pairSpace)  //nolint:errcheck // it works with less
	s.SetWriteBuffer(pairSpace) //nolint:errcheck // the same
	return s, nil
}

func (s *sockets) Write(b []byte) (int, error) { return s.WriteToUnix(b, s.vm) }

func (s *sockets) Close() error {
	os.Remove(s.path)
	return s.UnixConn.Close()
}

// Uplink is a port of a switch with a cable that the site does not have, as it leads out of it: to a tap.
type Uplink struct {
	At  fabric.End
	Tap string
}

// ParseUplink takes "leaf-1/swp64=tap9".
func ParseUplink(text string) (Uplink, error) {
	port, tap, _ := strings.Cut(text, "=")
	enclosure, port, _ := strings.Cut(port, "/")
	if enclosure == "" || port == "" || tap == "" {
		return Uplink{}, fmt.Errorf("%q is not SWITCH/PORT=NAME", text)
	}
	return Uplink{fabric.End{Enclosure: enclosure, Port: port}, tap}, nil
}

// outside is the other end of that cable. No enclosure has such a name.
func (u Uplink) outside() fabric.End { return fabric.End{Enclosure: "outside the site", Port: u.Tap} }

// Letters are what stands for a text in a Pattern.
var Letters = regexp.MustCompile(`%[a-z]`)

// Pattern leads from a host's port to the name of what its frames come from.
type Pattern struct {
	port *regexp.Regexp
	name string
}

// ParsePattern takes "host-%n/eth%c=tap%n-%c". Each letter after a % stands for the same text on both sides, without a slash,
// and is once in the port.
func ParsePattern(text string) (Pattern, error) {
	port, name, _ := strings.Cut(text, "=")
	if !strings.Contains(port, "/") || name == "" {
		return Pattern{}, fmt.Errorf("%q is not ENCLOSURE/PORT=NAME", text)
	}
	of := Letters.FindAllString(port, -1)
	for i, letter := range of {
		if slices.Contains(of[:i], letter) {
			return Pattern{}, fmt.Errorf("there is %s twice in %s, and it stands for one text", letter, port)
		}
	}
	re := regexp.MustCompile("^" + Letters.ReplaceAllStringFunc(regexp.QuoteMeta(port), func(letter string) string {
		return "(?P<" + letter[1:] + ">[^/]+)"
	}) + "$")
	for _, letter := range Letters.FindAllString(name, -1) {
		if re.SubexpIndex(letter[1:]) < 0 {
			return Pattern{}, fmt.Errorf("%q has %s after the = alone", text, letter)
		}
	}
	return Pattern{re, name}, nil
}

// of is the name for a port, "" where the pattern is not of that port.
func (p Pattern) of(e fabric.End) string { return p.Match(e) }

// Match is the name that the pattern leads to from a port, "" where the port is none of its.
func (p Pattern) Match(e fabric.End) string {
	found := p.port.FindStringSubmatch(e.Enclosure + "/" + e.Port)
	if found == nil {
		return ""
	}
	return Letters.ReplaceAllStringFunc(p.name, func(letter string) string { return found[p.port.SubexpIndex(letter[1:])] })
}
