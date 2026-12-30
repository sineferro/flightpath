// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

// simPort is an adapter's port in the stand-in for ibsim, and the client there.
type simPort struct {
	asked bool
	out   *net.UnixConn
	in    *net.UnixAddr
}

// sockets stands in for those of ibsim, by its own rules for clients.
type sockets struct {
	*testing.T
	f *Fabric

	mu    sync.Mutex
	ports map[string]*simPort // by the name of the node
	came  chan string         // each datagram, as NODE LID TO-PAIR FROM-PAIR MAD
	full  bool

	changes, had uint32 // of the tables, and what who waits for a change has
	waits        *net.UnixAddr
	replies      *net.UnixConn
	counted      chan string // as GUID/PORT and the rest
}

func (s *sockets) name(format string, v ...any) *net.UnixAddr {
	return &net.UnixAddr{Net: "unixgram", Name: "@" + s.f.socket + ":" + fmt.Sprintf(format, v...) + "\x00"}
}

func simSockets(t *testing.T, f *Fabric) *sockets {
	s := &sockets{T: t, f: f, ports: map[string]*simPort{}, came: make(chan string, 10),
		counted: make(chan string, 100)}
	for _, n := range f.topology.adapters() {
		s.ports[n.name] = new(simPort)
	}
	control, err := net.ListenUnixgram("unixgram", s.name("ctl"))
	if err != nil {
		t.Fatal(err)
	}
	s.replies = control
	over := make(chan struct{})
	go func() { defer close(over); s.control(control) }()
	t.Cleanup(func() { control.Close(); await.Within(t, over, "the sockets' end") })
	return s
}

func (s *sockets) control(c *net.UnixConn) {
	places := uint32(0)
	for m := make([]byte, 100); ; {
		n, from, err := c.ReadFromUnix(m)
		if err != nil {
			return
		}
		s.mu.Lock()
		word := func(at int) uint32 { return binary.NativeEndian.Uint32(m[at:]) }
		data := m[16:80]
		switch kind := word(8); {
		case n != 80 || word(0) != 0xdeadbeef:
			s.Errorf("a control message of %d bytes", n)
		case kind == 1:
			id, _, _ := bytes.Cut(data[12:44], []byte{0})
			var p *simPort
			for _, n := range s.f.topology.nodes {
				if n.id() == string(id) {
					p = s.ports[n.name]
				}
			}
			if s.full || p == nil {
				binary.NativeEndian.PutUint32(m[8:], 0)
				break
			}
			p.asked, p.in = word(16+8) == 1, s.name("in%d", word(16))
			if p.out, err = net.ListenUnixgram("unixgram", s.name("out%d", places)); err != nil {
				s.Error(err)
			}
			out := p.out
			s.Cleanup(func() { out.Close() })
			go s.serve(string(id), out)
			binary.NativeEndian.PutUint32(data, places)
			places++
		case kind == 11:
			from.Name += "\x00"
			s.had, s.waits = word(16), from
			s.tell()
			s.mu.Unlock()
			continue
		case kind == 12:
			s.counted <- fmt.Sprintf("%016x/%d %x", binary.NativeEndian.Uint64(data), word(16+24), data)
		default:
			s.Errorf("a control message of the kind %d", kind)
		}
		s.mu.Unlock()
		from.Name += "\x00" // which net cuts off
		c.WriteToUnix(m[:80], from)
	}
}

// tell answers who waits for a change of the tables, if there is one.
func (s *sockets) tell() {
	if s.waits == nil || s.had == s.changes {
		return
	}
	m := make([]byte, 80)
	for i, v := range []uint32{0xdeadbeef, 0, 11, 64, s.changes} {
		binary.NativeEndian.PutUint32(m[4*i:], v)
	}
	if _, err := s.replies.WriteToUnix(m, s.waits); err != nil {
		s.Log(err) // who asked may be gone
	}
	s.waits = nil
}

// serve tells what a client sends, at the port of a node.
func (s *sockets) serve(id string, out *net.UnixConn) {
	for m := make([]byte, 300); ; {
		n, err := out.Read(m)
		if err != nil {
			return
		}
		for _, node := range s.f.topology.nodes {
			if node.id() == id {
				s.came <- fmt.Sprintf("%s %x %x %x %x", node.name, m[:2], m[8:12], m[12:16], m[32:n])
			}
		}
	}
}

// send gives a client a datagram from a LID to a queue pair, with ibsim's status.
func (s *sockets) send(p *simPort, lid uint16, to, status uint32, mad []byte) {
	m := make([]byte, 288)
	binary.BigEndian.PutUint16(m[4:], lid)
	binary.BigEndian.PutUint32(m[8:], to)
	binary.BigEndian.PutUint32(m[16:], status)
	copy(m[32:], mad)
	p.out.WriteToUnix(m, p.in)
}

func (s *sockets) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func datagram(class, method, last byte) []byte {
	mad := make([]byte, 256)
	mad[0], mad[1], mad[2], mad[3], mad[255] = 1, class, 1, method, last
	return mad
}

func TestJoinNeedsAPlace(t *testing.T) {
	f, _, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := simSockets(t, f)
	s.set(func() { s.full = true })
	f.Data = Data{Listen: "127.0.0.1:0", Ports: dataPorts(t, "b/hca0")}
	if _, _, err := f.join(t.Context(), quiet); !errors.Is(err, errRefused) || !strings.Contains(err.Error(), "b/hca0") {
		t.Error(err)
	}
}

func TestServeJoinsTheCards(t *testing.T) {
	tr := standIns(t)
	f, _, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := simSockets(t, f).ports["b/hca0"]
	at := standin.FreeUDP(t)
	m := newManaged(t, triedCables...)
	tr.with = func(served *Fabric) {
		served.socket, served.Data = f.socket, Data{Listen: at, Ports: dataPorts(t, "b/hca0")}
		served.Limits = Limits{Each: aLimit}
		if err := os.MkdirAll(served.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(served.tablesFile(), m.written(0), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	tr.serve(triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	card := newCard(t, uint64(tr.f.GUIDs()["b/hca0"]), at)
	card.connect()
	card.isActive(lidNamed("b/hca0"))
	if p, err := tr.f.Period(t.Context()); err != nil || p.Verdict != fabric.CannotTell || p.Seconds <= 0 {
		t.Errorf("the first period is %+v, %v", p, err)
	}
	// OpenSM is killed for want of power, and the card keeps its place.
	tr.clients.Store("5", firstClient)
	tr.src.set(triedCables, "a")
	tr.told("X 4")
	tr.src.set(triedCables)
	tr.opensm()
	if len(tr.commands) > 0 {
		t.Errorf("ibsim was told %q", <-tr.commands)
	}
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	if _, err := p.out.WriteToUnix(nil, p.in); err == nil {
		t.Error("its place is still there")
	}
	card.until("its link is down", func() bool { return !card.up })
}

func TestServeNeedsRoomForTheCards(t *testing.T) {
	for _, c := range []struct {
		banner string
		cards  int
		fits   bool
	}{{"", 8, true}, {"", 9, false}, {"MaxClients     = 12\n", 10, true}, {"MaxClients     = 12\n", 11, false}} {
		f := &Fabric{Config: Config{Data: Data{Ports: make([]DataPort, c.cards)}}}
		places, err := talk(t, "Network simulator ready.\n"+c.banner+prompt, func(string) string { return prompt }).ready()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.hasRoom(places); (err == nil) != c.fits {
			t.Errorf("%d cards with %q: %v", c.cards, c.banner, err)
		}
	}
	tr := standIns(t)
	tr.with = func(f *Fabric) { f.Data.Ports = make([]DataPort, 9) }
	if err := tr.serve(triedCables).ends(); err == nil || !strings.Contains(err.Error(), "build-ibsim.sh") {
		t.Error("it is served with", err)
	}
	if err := new(Fabric).hasRoom(1); err != nil {
		t.Error("there is no card, and", err)
	}
}
