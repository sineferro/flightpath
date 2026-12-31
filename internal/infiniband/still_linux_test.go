// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/ipv4"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/libhootl/net/iblink"
)

const (
	probeSize = probeData + 24 // of a packet of still.sends, as it counts
	probeTook = probeSize * aSecond / aLimit
)

// still is the hub of Measure, and nothing runs: the test reads, writes and has time go by, and programs waited for nothing.
type still struct {
	*testing.T
	*hub
	now      int64
	messages []ipv4.Message
	written  int
	timer    *time.Timer
}

func newStill(t *testing.T) *still {
	t.Helper()
	h, err := newProbed(aLimit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.leave)
	s := &still{T: t, hub: h, messages: make([]ipv4.Message, burst), timer: time.NewTimer(time.Hour)}
	for i := range s.messages {
		s.messages[i].Buffers = make([][]byte, 1)
	}
	s.now = h.clock()
	h.clock = func() int64 { return s.now }
	h.waited = func() strain { return strain{each: []usage{{}}} }
	for card := range 4 {
		s.reads(1000+card, iblink.Link(iblink.Connect, s.guid(card)))
	}
	s.writes(0)
	s.period()
	return s
}

// guid is that of a card, of which there are four.
func (s *still) guid(card int) uint64 {
	return uint64(s.fabric.topology.adapter(s.links[card].A).portGUID())
}

func (s *still) line(card int) *line { return s.plan[s.cards[s.guid(card)].port].line }

// reads has the hub read what a card sent, from a port of its computer.
func (s *still) reads(port int, datagrams ...[]byte) {
	var all []ipv4.Message
	from := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
	for _, b := range datagrams {
		all = append(all, ipv4.Message{Buffers: [][]byte{b}, N: len(b), Addr: from})
	}
	s.takeAll(all, 0)
}

func (s *still) says(card int, sent uint64) {
	s.reads(1000+card, iblink.Total(iblink.Waits, sent, s.guid(card)))
}

func (s *still) sends(from, to, count int) {
	b := dataPacket(probeLID(to), probeLID(from), pairOfData, probeData, s.guid(from))
	s.reads(1000+from, slices.Collect(func(yield func([]byte) bool) {
		for range count {
			if !yield(bytes.Clone(b)) {
				return
			}
		}
	})...)
}

// writes has the hub write all that it has, for so long at each burst, and gives the packets and the last credit.
func (s *still) writes(took int64) (packets int, may uint64) {
	for {
		if s.written = s.fill(s.messages, s.written, s.timer); s.written == 0 {
			return packets, may
		}
		for _, m := range s.messages[:s.written] {
			switch p, err := iblink.Parse(m.Buffers[0]); {
			case err != nil:
				s.Error(err)
			case p.Command == iblink.Credit:
				may = p.Total
			case p.Pair > 1:
				packets++
			}
		}
		s.now += took
	}
}

func (s *still) goesOn(by time.Duration) {
	s.now += int64(by)
	s.atAlarm()
}

func (s *still) verdict(want fabric.Verdict, because ...string) fabric.Period {
	s.Helper()
	p := s.period()
	if p.Verdict != want || len(p.Because) != len(because) {
		s.Errorf("the period is %s, %q, want %s, %q", p.Verdict, p.Because, want, because)
		return p
	}
	for i, text := range because {
		if !strings.Contains(p.Because[i], text) {
			s.Errorf("it says %q, want %q", p.Because[i], text)
		}
	}
	return p
}

func TestNewCablesWhilePacketsAreDue(t *testing.T) {
	for name, change := range map[string]func(*still){
		"cables": func(s *still) { s.follow(nil, slices.Clone(s.links)) },
		"tables": func(s *still) { s.follow(s.tables, nil) },
	} {
		s := newStill(t)
		s.says(0, 0)
		s.sends(0, 2, 31)
		s.now += 3 * probeTook // and the alarm is late
		change(s)
		s.period()
		s.goesOn(time.Second)
		if n, may := s.writes(0); n != 31 || may < 31*probeSize+room*3/4 {
			t.Errorf("%s: %d packets go on, and the card may have sent %d", name, n, may)
		}
	}
}

func TestWhatHasArrivedOutlivesItsCable(t *testing.T) {
	s := newStill(t)
	s.sends(0, 2, 2)
	s.now += 4 * probeTook // and the alarm is late
	links := slices.Clone(s.links)
	links[0].Up, links[2].Up = false, false
	s.follow(nil, links)
	s.goesOn(time.Second)
	if n, _ := s.writes(0); n != 1 {
		t.Errorf("%d packets arrive, and one was there before the cables were pulled", n)
	}
}

// The writer does not wait for the alarm.
func TestWhatIsDueIsWritten(t *testing.T) {
	s := newStill(t)
	s.sends(0, 2, 1)
	s.now += 4 * probeTook
	if n, _ := s.writes(0); n != 1 {
		t.Errorf("%d packets are written", n)
	}
}

func TestCreditsForWhatDoesNotWait(t *testing.T) {
	for name, c := range map[string]struct {
		to  int
		out bool
	}{"to itself": {0, false}, "without a cable": {2, true}} {
		s := newStill(t)
		s.says(0, 0)
		links := slices.Clone(s.links)
		links[0].Up = !c.out
		s.follow(nil, links)
		s.writes(0)
		s.sends(0, c.to, 31)
		if _, may := s.writes(0); may < 31*probeSize+room*3/4 {
			t.Errorf("%s: the card may have sent %d", name, may)
		}
	}
}

func TestACardThatMovesDoesNotWait(t *testing.T) {
	s := newStill(t)
	s.says(0, 0)
	s.writes(0)
	b := dataPacket(probeLID(0), probeLID(0), pairOfData, probeData, s.guid(0))
	for range 20 {
		s.reads(2000, bytes.Clone(b))
	}
	if _, may := s.writes(0); may != 0 {
		t.Errorf("a card that did not say that it waits is told that it may have sent %d", may)
	}
}

// What is read finds the network as it is by then, and has the alarm set.
func TestWhatIsReadIsOfNow(t *testing.T) {
	s := newStill(t)
	s.now += aSecond
	s.sends(0, 2, 1)
	if at := s.now + probeTook; len(s.limits.due) != 1 || s.limits.due[0].at != at || s.set != s.now+int64(shortest) {
		t.Errorf("the alarm is set to %d for %+v, want %d", s.set, s.limits.due, at)
	}
}

func TestSmallPacketsTakeLittle(t *testing.T) {
	s := newStill(t)
	b := make([]byte, iblink.MaxSize+1)
	n := copy(b, dataPacket(probeLID(2), probeLID(0), pairOfData, 8, s.guid(0)))
	all := []ipv4.Message{{Buffers: [][]byte{b}, N: n, Addr: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1000}}}
	s.takeAll(all, 0)
	if kept := s.line(0).sending.datagram; cap(kept) > 2*n || &all[0].Buffers[0][0] != &b[0] {
		t.Errorf("%d bytes are kept for %d", cap(kept), n)
	}
}

func TestAPeriodOfAHub(t *testing.T) {
	s := newStill(t)
	const (
		onTheWay = 4 * probeTook
		late     = 10 * time.Millisecond
	)
	s.sends(0, 2, 1)
	s.goesOn(time.Duration(onTheWay))
	s.writes(0)
	s.now += aSecond
	s.verdict(fabric.Kept)

	s.says(0, 0)
	s.writes(aSecond)
	s.verdict(fabric.NotKept, "only 0.0% of the time to spare")

	const tardy = "sent 100.0% of the packets later than a full buffer takes to empty, and one 9.835ms late"
	s.sends(0, 2, 1)
	s.goesOn(late)
	s.writes(0)
	s.now += aSecond
	s.verdict(fabric.NotKept, tardy)

	// A card that would send the next one at once hears of the last too late.
	for range 2 {
		for range aSecond/int64(late) + 1 {
			s.sends(0, 2, 1)
			s.goesOn(late)
			s.writes(0)
		}
		s.verdict(fabric.NotKept, tardy, "had nothing to carry for 98")
	}

	s.unread = 3
	s.lookAround(true) // it is said, and counted anew
	s.now += aSecond
	s.verdict(fabric.NotKept, "lost 3 datagrams")
	s.sends(0, 2, 1)
	s.now += aSecond
	s.verdict(fabric.Kept)
}

func TestWindowsOfAHub(t *testing.T) {
	s := newStill(t)
	waited := time.Duration(0)
	s.waited = func() strain { return strain{each: []usage{{waited, waited}}} }
	s.sends(0, 2, 1)
	for look := range 20 {
		if look == 7 {
			waited += time.Second
		}
		s.now += aSecond / 2
		s.lookAround(true)
	}
	if p := s.verdict(fabric.NotKept, "in 1.0 s of 10.0 s, and this is the worst: programs"); !near(p.Spoiled, .1, 1e-9) {
		t.Errorf("%v of it is spoiled", p.Spoiled)
	}
	s.sends(0, 2, 1)
	s.now += aSecond
	if p := s.verdict(fabric.Kept); p.Spoiled != 0 {
		t.Errorf("%v of the next one is spoiled", p.Spoiled)
	}
	s.now, waited = s.now+aSecond, waited+time.Second
	s.verdict(fabric.NotKept, "processor 0 for 100%")
}
