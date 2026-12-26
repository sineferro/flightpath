// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

// card is a host's end of a port, in memory.
type card struct {
	in, out chan []byte
	over    chan struct{}
}

func (c *card) Read(b []byte) (int, error) {
	select {
	case frame, more := <-c.in:
		if !more {
			return 0, io.EOF
		}
		return copy(b, frame), nil
	case <-c.over:
		return 0, io.EOF
	}
}

func (c *card) Write(b []byte) (int, error) {
	select {
	case c.out <- b:
		return len(b), nil
	case <-c.over:
		return 0, io.EOF
	}
}

func (c *card) Close() error { close(c.over); return nil }

// site is a fabric.Source.
type site struct {
	mu      sync.Mutex
	state   fabric.State
	changed chan struct{}
}

func (s *site) State() (fabric.State, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.changed
}

func end(text string) fabric.End {
	enclosure, port, _ := strings.Cut(text, "/")
	return fabric.End{Enclosure: enclosure, Port: port}
}

// cabled takes cables as "host-a/eth0 leaf-1/swp1", with "out", "to=leaf-1/swp7", "loss=0.5" and "delay=2s" after that.
func cabled(cables ...string) []fabric.Link {
	var links []fabric.Link
	for _, c := range cables {
		words := strings.Fields(c)
		l := fabric.Link{A: end(words[0]), B: end(words[1]), Up: true}
		for _, w := range words[2:] {
			var err error
			switch key, value, _ := strings.Cut(w, "="); key {
			case "out":
				l.Up = false
			case "to":
				l.To = end(value)
			case "loss":
				l.Loss, err = strconv.ParseFloat(value, 64)
			case "delay":
				l.Delay, err = time.ParseDuration(value)
			}
			if err != nil {
				panic(err)
			}
		}
		links = append(links, l)
	}
	return links
}

// record is a log that is read while it is written.
type record struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (r *record) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.text.Write(b)
}

func (r *record) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.text.String()
}

// lab is a fabric that is served in a synctest bubble, so its time is the test's.
type lab struct {
	*testing.T
	f     *Fabric
	src   *site
	log   record
	cards map[string]*card // by port
	racks []*rack
	over  chan error
	stop  func()

	mu   sync.Mutex      // as a sleep in the bubble puts nothing in order
	none map[string]bool // ports that nothing is made for yet
	told []string        // by Trouble, "" for nothing
}

func patterns(t testing.TB, texts ...string) (all []Pattern) {
	for _, text := range texts {
		p, err := ParsePattern(text)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
	}
	return all
}

func newLab(t *testing.T, cables ...string) *lab {
	l := &lab{T: t, cards: map[string]*card{}, none: map[string]bool{}, over: make(chan error, 1),
		src: &site{state: fabric.State{Links: cabled(cables...)}, changed: make(chan struct{})}}
	l.f = New(Config{Dir: t.TempDir(), Taps: patterns(t, "host-%n/eth%c=x"), Seed: 1},
		slog.New(slog.NewTextHandler(&l.log, nil)))
	remote, err := ParseRemote("rack-%n/eth%c")
	if err != nil {
		t.Fatal(err)
	}
	l.f.Remote = []Pattern{remote}
	l.f.Trouble = func(err error) {
		text := ""
		if err != nil {
			text = err.Error()
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		l.told = append(l.told, text)
	}
	l.f.open = func(e fabric.End) (conn, error) {
		name := e.Enclosure + "/" + e.Port
		l.mu.Lock()
		none := l.none[name]
		l.mu.Unlock()
		switch {
		case none:
			return nil, io.ErrUnexpectedEOF
		case strings.HasPrefix(name, "rack-"):
			return l.f.connect(e)
		}
		l.cards[name] = &card{make(chan []byte), make(chan []byte, 1<<16), make(chan struct{})}
		return l.cards[name], nil
	}
	return l
}

func (l *lab) serve() {
	ctx, cancel := context.WithCancel(l.Context())
	began := make(chan struct{})
	go func() { l.over <- l.f.Serve(ctx, l.src, func(string) { close(began) }) }()
	l.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-l.over; err != nil {
			l.Error(err)
		}
	})
	synctest.Wait()
	select {
	case <-began:
	default:
		l.Fatal("it did not begin")
	}
}

// with runs a test in a lab that is served.
func with(t *testing.T, cables []string, test func(*lab)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, cables...)
		l.serve()
		defer l.stop()
		test(l)
	})
}

func (l *lab) site(cables ...string) {
	l.src.mu.Lock()
	l.src.state = fabric.State{Links: cabled(cables...)}
	close(l.src.changed)
	l.src.changed = make(chan struct{})
	l.src.mu.Unlock()
	synctest.Wait()
}

// address is a station's, made of its name.
func address(name string) []byte {
	if name == "all" {
		return bytes.Repeat([]byte{0xff}, 6)
	}
	return append([]byte{0x52}, (name + "     ")[:5]...)
}

func frame(dst, src, text string) []byte {
	return append(binary.BigEndian.AppendUint16(slices.Concat(address(dst), address(src)), 0x0800), text...)
}

// open says whether a port's card has a link, as the port is open.
func (l *lab) open(port string) bool {
	l.fresh()
	c := l.cards[port]
	if c == nil {
		return false
	}
	select {
	case <-c.over:
		return false
	default:
		return true
	}
}

// put has a port's host send a frame, which has gone as far as it goes before put is over. It is lost where the port is not open.
func (l *lab) put(port string, frame []byte) {
	l.Helper()
	l.fresh()
	select {
	case l.cards[port].in <- frame:
	case <-l.cards[port].over:
	case <-time.After(time.Hour):
		l.Fatalf("nobody reads from %s", port)
	}
	synctest.Wait()
}

// got is what came to a port since the last time but for LLDP.
func (l *lab) got(port string) (texts []string) {
	for _, b := range l.raw(port) {
		if binary.BigEndian.Uint16(b[12:]) != etherLLDP {
			texts = append(texts, string(b[header:]))
		}
	}
	return texts
}

func (l *lab) raw(port string) (frames [][]byte) {
	l.fresh()
	for {
		select {
		case b := <-l.cards[port].out:
			frames = append(frames, b)
		default:
			return frames
		}
	}
}

// expect fails the test unless each port got these texts and no other did anything.
func (l *lab) expect(what string, want map[string][]string) {
	l.Helper()
	for port := range l.cards {
		if got := l.got(port); !slices.Equal(got, want[port]) {
			l.Errorf("%s: %s got %q, want %q", what, port, got, want[port])
		}
	}
}

// seen is the last that a port was told by LLDP since the last time, as "PORT of SYSTEM to DESCRIPTION", "" for nothing.
func (l *lab) seen(port string) string {
	last := ""
	for _, b := range l.raw(port) {
		if n, hold, err := readLLDP(b[header:]); binary.BigEndian.Uint16(b[12:]) == etherLLDP && err == nil && hold == lldpHold {
			last = n.Port + " of " + n.System + " to " + n.PortDescription
		}
	}
	return last
}

func (l *lab) neighbours() map[string]Neighbour {
	l.Helper()
	var all map[string]Neighbour
	b, err := os.ReadFile(l.f.Neighbours())
	if err == nil {
		err = json.Unmarshal(b, &all)
	}
	if err != nil {
		l.Fatal(err)
	}
	return all
}

// missing has a port be there or not while Serve runs.
func (l *lab) missing(name string, is bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.none[name] = is
}

// trouble fails the test unless this is all that Trouble was told since the last time.
func (l *lab) trouble(what string, want ...string) {
	l.Helper()
	synctest.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !slices.Equal(l.told, want) {
		l.Errorf("%s: it tells of %q, want %q", what, l.told, want)
	}
	l.told = nil
}

func pass(d time.Duration) { time.Sleep(d); synctest.Wait() }
