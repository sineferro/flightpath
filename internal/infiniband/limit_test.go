// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/libhootl/net/iblink"
)

const (
	aLimit      = 100_000_000
	words       = 1030 // of a packet with 4096 bytes of data
	aPacketSize = 4 * words
	aSecond     = int64(time.Second)
	aPacket     = 4 * words * aSecond / aLimit // how long it takes over a cable
	spineOut    = 4                            // of twoSpines, leaf-1 to spine-1
)

var twoSpines = []string{"a/hca0 leaf-1/p1", "b/hca0 leaf-1/p2", "c/hca0 leaf-2/p1", "d/hca0 leaf-2/p2",
	"leaf-1/p3 spine-1/p1", "leaf-1/p4 spine-2/p1", "leaf-2/p3 spine-1/p2", "leaf-2/p4 spine-2/p2"}

// limited is a fabric whose cables have a limit, in its own time: nothing here waits for a clock.
type limited struct {
	*managed
	*limiter
	plan    plan
	arrived map[string][]int64 // when each came, by "ac" for one from a to c
	lost    uint64
	spent   int
}

func newLimited(t testing.TB, of Limits, cables ...string) *limited {
	t.Helper()
	n := &limited{managed: newManaged(t, cables...), arrived: map[string][]int64{}}
	n.limiter = &limiter{limits: of, lines: map[port]*line{}, full: &n.lost, spent: func([]byte) { n.spent++ },
		arrive: func(at *end, l *load) bool {
			way := string([]byte{byte(l.From-10) + 'a', at.name[0]})
			n.arrived[way] = append(n.arrived[way], n.now)
			return true
		}}
	n.refit()
	return n
}

func (n *limited) refit() {
	n.plan = n.topology.newPlan(n.tables, n.links, n.tallies)
	n.fit(n.plan, n.links)
}

// bySpine has the destination choose the spine of twoSpines: a and c have the first, and b and d the second. With the cable
// between leaf-1 and spine-1 out all go by the second.
func (n *limited) bySpine(out bool) *limited {
	n.links[spineOut].Up = !out
	for i, h := range "abcd" {
		lid, up, leaf := lidNamed(string(h)), byte(3+i%2), byte(1+i/2)
		if out {
			up = 4
		}
		n.of([]string{"leaf-2", "leaf-1"}[i/2]).unicast[lid] = up
		n.of("spine-1").unicast[lid], n.of("spine-2").unicast[lid] = leaf, leaf
	}
	n.refit()
	return n
}

// at is the port of a switch, or that of a card by its one letter.
func (n *limited) at(name string, number int) *line {
	if len(name) == 1 {
		name += "/hca0"
	}
	return n.plan[port{n.node(name), number}].line
}

func (n *limited) sends(way string, words int) {
	n.limiter.send(n.at(way[:1], 1).end, iblink.Packet{Local: iblink.Local{From: lidNamed(way), To: lidNamed(way[1:])},
		Key: 0xffff, Words: words, Pair: 2}, []byte(way))
}

// sending has each way of a card take turns, with as much as the card has credits for: count packets each, or without an end.
func (n *limited) sending(count int, ways ...string) {
	of := map[string][]string{}
	for _, way := range ways {
		of[way[:1]] = append(of[way[:1]], way)
	}
	for _, card := range slices.Sorted(maps.Keys(of)) {
		l, next, filling := n.at(card, 1), 0, false
		l.left = func() {
			if filling {
				return
			}
			filling = true
			for l.end.live && l.queued+4*words <= room && next < count*len(of[card]) {
				next++
				n.sends(of[card][next%len(of[card])], words)
			}
			filling = false
		}
		l.left()
	}
}

// drain is until nothing more happens.
func (n *limited) drain() {
	for len(n.due) > 0 {
		n.run(n.due[0].at)
	}
}

// empty says what still holds something, which would be lost to the cables for good.
func (n *limited) empty(t *testing.T) {
	t.Helper()
	for at, l := range n.lines {
		if l.held != 0 || l.queued != 0 || l.sending != nil {
			t.Errorf("%s/%d holds %d bytes, has %d queued and is sending %t", at.name, at.number, l.held, l.queued,
				l.sending != nil)
		}
	}
	if n.waiting != 0 {
		t.Errorf("%d packets are said to wait", n.waiting)
	}
}

func near(a, b, by float64) bool { return math.Abs(a-b) <= by }

func TestSharesOfALimit(t *testing.T) {
	for _, c := range []struct {
		name   string
		limits Limits
		out    bool
		ways   string
		want   []float64
	}{
		{"alone", Limits{Each: aLimit}, false, "ac bd", []float64{1, 1}},
		{"two to one", Limits{Each: aLimit}, false, "ac bc", []float64{.5, .5}},
		{"two that share a cable before they meet a third", Limits{Each: aLimit}, false, "ac bc dc", []float64{.25, .25, .5}},
		{"both ways at once", Limits{Each: aLimit}, false, "ac bd ca db", []float64{1, 1, 1, 1}},
		{"a cable is out", Limits{Each: aLimit}, true, "ac bd ca db", []float64{.5, .5, .5, .5}},
		{"one cable is slower", Limits{Each: aLimit, Of: map[fabric.End]int64{{Enclosure: "spine-1", Port: "p2"}: aLimit / 4}},
			false,
			"ac bd", []float64{.25, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			n, ways := newLimited(t, c.limits, twoSpines...).bySpine(c.out), strings.Fields(c.ways)
			n.sending(math.MaxInt32, ways...)
			n.run(aSecond)
			before := map[string]int{}
			for _, way := range ways {
				before[way] = len(n.arrived[way])
			}
			n.run(2 * aSecond)
			for i, way := range ways {
				if got := float64(len(n.arrived[way])-before[way]) * 4 * words / aLimit; !near(got, c.want[i], .001) {
					t.Errorf("%s has %.4f of a cable, want %.2f", way, got, c.want[i])
				}
			}
		})
	}
}

// Every card sends as much to every other. The fullest cable has three parts of it, and four with one cable out.
func TestAllToAllTakesLongerWithoutACable(t *testing.T) {
	took := func(out bool) float64 {
		n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(out)
		n.sending(2000, strings.Fields("ab ac ad bc bd ba cd ca cb da db dc")...)
		n.drain()
		n.empty(t)
		last := int64(0)
		for way, all := range n.arrived {
			if len(all) != 2000 {
				t.Errorf("%d arrive on %s", len(all), way)
			}
			last = max(last, all[len(all)-1])
		}
		return float64(last) / float64(2000*aPacket)
	}
	both, one := took(false), took(true)
	t.Logf("%.3f and %.3f, which is %.3f", both, one, one/both)
	if both < 3 || one < 4 || !near(one/both, 4./3, .05) {
		t.Errorf("it takes %.3f and %.3f of what one card has for another, which is %.3f of it", both, one, one/both)
	}
}

func TestWhatAPeriodCounts(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	n.sending(math.MaxInt32, "ac", "bc", "dc")
	n.run(aSecond)
	for _, l := range n.lines {
		l.settle()
		l.carried = carried{}
	}
	n.run(2 * aSecond)
	for _, c := range []struct {
		name             string
		number           int
		carried, stopped float64
	}{{"a", 1, .25, .75}, {"leaf-1", 3, .5, .5}, {"d", 1, .5, .5}, {"leaf-2", 1, 1, 0}, {"leaf-2", 2, 0, 0}} {
		l := n.at(c.name, c.number)
		l.settle()
		if got := float64(l.bytes) / aLimit; !near(got, c.carried, .001) || l.packets != l.bytes/(4*words) {
			t.Errorf("%s/%d carried %.3f in %d packets, want %.2f", c.name, c.number, got, l.packets, c.carried)
		}
		if got := float64(l.stopped) / float64(aSecond); !near(got, c.stopped, .001) || l.lost != 0 || l.starved != 0 {
			t.Errorf("%s/%d waited %.3f, lost %d and lacked %d, want %.2f", c.name, c.number, got, l.lost, l.starved, c.stopped)
		}
	}
}

// Two ways of one card go in step. If the last to come were lost, one way would have it all.
func TestACardThatCannotWaitLosesAtRandom(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	sent := 0
	for at := int64(0); at < 2*aSecond; at += aPacket / 2 {
		n.run(at)
		n.sends([]string{"ac", "ad"}[sent%2], words)
		sent++
	}
	n.drain()
	n.empty(t)
	c, d, lost := len(n.arrived["ac"]), len(n.arrived["ad"]), int(n.at("a", 1).lost)
	if all := float64(sent) / 2; !near(float64(c), all/2, all/20) || !near(float64(d), all/2, all/20) {
		t.Errorf("of %d packets %d and %d arrive", sent, c, d)
	}
	if c+d+lost != sent || n.spent != lost || n.counts()["a/hca0/1"].discards != uint16(lost) {
		t.Errorf("of %d packets %d arrive, %d are lost and %d buffers are back", sent, c+d, lost, n.spent)
	}
}

func TestDelayWithALimit(t *testing.T) {
	const delay = 10 * time.Millisecond
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	n.links[2].Delay = delay
	n.refit()
	n.sends("dc", words)
	n.drain()
	if want := []int64{2*aPacket + int64(delay)}; !slices.Equal(n.arrived["dc"], want) {
		t.Errorf("it arrives at %v, want %v", n.arrived["dc"], want)
	}
	// What is on a long cable has its place at the other end, so more than a buffer in each delay there is not.
	n.sending(math.MaxInt32, "dc")
	n.run(n.now + aSecond)
	if got, most := len(n.arrived["dc"])*4*words, room*int(aSecond/int64(delay)); got > most || got < most*9/10 {
		t.Errorf("%d bytes arrive in a second, and %d can", got, most)
	}
	n.at("d", 1).left = nil
	n.links[2].Up = false
	n.refit()
	n.drain()
	n.empty(t)
}

func TestLossWithALimit(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	n.links[2].Loss = 1
	n.refit()
	n.sending(100, "dc")
	n.drain()
	n.empty(t)
	if got := n.counts()["c/hca0/1"]; len(n.arrived) != 0 || got.errors != 100 || got.got != 0 || n.spent != 100 {
		t.Errorf("%v arrive, and %+v is counted", n.arrived, got)
	}
}

// The cable is pulled with packets before it, on it and behind it, and those who wait for them wait no longer.
func TestACableIsPulledWhilePacketsWait(t *testing.T) {
	for _, pulled := range []int{0, 2, 4, 6} { // of a, of c, and on both sides of the spine
		n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
		n.sending(math.MaxInt32, "ac", "bc", "dc")
		n.run(aSecond)
		if n.waiting < 60 {
			t.Fatal("only", n.waiting, "wait")
		}
		n.links[pulled].Up = false
		n.refit()
		n.run(2 * aSecond)
		n.links[pulled].Up = true
		n.refit()
		n.at("a", 1).left() // as its card is told of its credits
		n.run(3 * aSecond)
		before := len(n.arrived["ac"])
		n.run(4 * aSecond)
		if got := float64(len(n.arrived["ac"])-before) * 4 * words / aLimit; !near(got, .25, .001) {
			t.Errorf("after cable %d was out a has %.3f", pulled, got)
		}
		for _, card := range "abd" {
			n.at(string(card), 1).left = nil
		}
		n.drain()
		n.empty(t)
	}
}

func TestAGroupWithALimit(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	n.join("leaf-1", 1, 2, 3)
	n.join("spine-1", 1, 2)
	n.join("leaf-2", 1, 2, 3)
	toGroup := func() {
		n.limiter.send(n.at("a", 1).end, iblink.Packet{Local: iblink.Local{From: lidNamed("a"), To: aGroup},
			Key: 0xffff, Words: words, Pair: 2}, []byte("g"))
	}
	toGroup()
	n.drain()
	want := map[string][]int64{"ab": {2 * aPacket}, "ac": {4 * aPacket}, "ad": {4 * aPacket}}
	if !maps.EqualFunc(n.arrived, want, slices.Equal) {
		t.Errorf("it arrives as %v, want %v", n.arrived, want)
	}
	n.empty(t)
	// By the other spine too it goes round and round, and becomes more each time.
	n.join("leaf-1", 4)
	n.join("leaf-2", 4)
	n.join("spine-2", 1, 2)
	toGroup()
	n.drain()
	n.empty(t)
	if hops := len(n.arrived["ab"]); hops > maxHops {
		t.Errorf("b has it %d times", hops)
	}
}

func TestNoRoomForMorePackets(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...)
	n.waiting = maxWaiting - aPacketSize + 1
	n.sends("ab", words)
	if n.waiting != maxWaiting-aPacketSize+1 || n.lost != 1 || n.spent != 1 || n.at("a", 1).lost != 0 || len(n.due) != 0 {
		t.Errorf("%d wait, and %d are counted as lost", n.waiting, n.lost)
	}
}

// Only flightpath's own lateness counts, and that as long as nothing was there to send.
func TestNothingToSend(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	l := n.at("a", 1)
	n.late = 1000
	for _, c := range []struct{ idle, want int64 }{{700, 700}, {5000, 1700}} {
		n.sends("ac", words)
		n.run(n.now + aPacket + c.idle)
		n.sends("ac", words)
		if l.starved != c.want {
			t.Errorf("after %d it had nothing for %d, want %d", c.idle, l.starved, c.want)
		}
		n.drain()
		l.since = n.now // the next pair begins without a pause
	}
}

// Three cards keep to their credits with the smallest packets.
func TestSmallPacketsHaveRoom(t *testing.T) {
	const small = 7 // words
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	most, filling := 0, false
	for _, way := range []string{"ac", "bc", "dc"} {
		l := n.at(way[:1], 1)
		l.left = func() {
			for !filling && l.queued+4*small <= room {
				filling = true
				n.sends(way, small)
				filling = false
			}
			most = max(most, n.waiting/(4*small))
		}
		l.left()
	}
	n.run(aSecond / 20)
	if most < 1<<15 || n.lost != 0 {
		t.Errorf("of %d packets %d were lost", most, n.lost)
	}
	for _, l := range n.lines {
		if l.lost != 0 {
			t.Errorf("%d were lost at %s", l.lost, l.name())
		}
	}
}

// newRing has four switches in a ring, and packets go all the same way round.
func newRing(t *testing.T) *limited {
	t.Helper()
	n := newLimited(t, Limits{Each: aLimit}, "a/hca0 s1/p1", "b/hca0 s2/p1", "c/hca0 s3/p1", "d/hca0 s4/p1", "s1/p2 s2/p3",
		"s2/p2 s3/p3", "s3/p2 s4/p3", "s4/p2 s1/p3")
	for i := range 4 {
		for lid := range 4 {
			n.of(fmt.Sprintf("s%d", i+1)).unicast[10+lid] = 2
		}
		n.of(fmt.Sprintf("s%d", i+1)).unicast[10+i] = 1
	}
	return n
}

func TestACircleThatWaitsForItself(t *testing.T) {
	n := newRing(t)
	n.sending(1000, "ad", "ba", "cb", "dc")
	n.run(aSecond / 1000)
	if all := n.loosen(); len(all) != 0 {
		t.Fatal("it is only busy, and gives up", len(all))
	}
	n.drain()
	if n.waiting == 0 {
		t.Fatal("nothing waits, so this shows nothing")
	}
	for range 1000 {
		all := n.loosen()
		if len(all) == 0 {
			break
		}
		if l := all[0]; l.end.number != 2 || l.end.name[0] != 's' || l.given == 0 {
			t.Fatalf("it gives up %d packets at %s/%d", l.given, l.end.name, l.end.number)
		}
		n.drain()
	}
	n.empty(t)
	arrived, given := 0, int64(0)
	for _, all := range n.arrived {
		arrived += len(all)
	}
	for _, l := range n.lines {
		given += l.given
	}
	if int64(arrived)+given != 4000 || arrived < 1000 {
		t.Errorf("%d arrive and %d are given up", arrived, given)
	}
}

func TestParseLimits(t *testing.T) {
	leaf, host := fabric.End{Enclosure: "leaf-1", Port: "p3"}, fabric.End{Enclosure: "host-1", Port: "hca0"}
	for text, want := range map[string]Limits{
		"":        {},
		"30MB/s":  {Each: 30_000_000},
		"100GB/s": {Each: maxLimit},
		"leaf-1/p3=1MB/s 2GB/s host-1/hca0=30MB/s": {2_000_000_000, map[fabric.End]int64{leaf: minLimit, host: 30_000_000}},
	} {
		got, err := ParseLimits(strings.Fields(text))
		if err != nil || got.Each != want.Each || !maps.Equal(got.Of, want.Of) {
			t.Errorf("%q is %v, %v", text, got, err)
		}
	}
	for text, want := range map[string]string{
		"30":                        "whole number of MB/s or GB/s",
		"30MB":                      "whole number",
		"30Mb/s":                    "whole number",
		"2.5GB/s":                   "whole number",
		"+3MB/s":                    "whole number",
		"-3MB/s":                    "whole number",
		"MB/s":                      "whole number",
		"0MB/s":                     "from 1MB/s to 100GB/s",
		"101GB/s":                   "from 1MB/s to 100GB/s",
		"30MB/s 40MB/s":             "second limit for all",
		"leaf-1/p3=1MB/s":           "none for all others",
		"30MB/s leaf-1=1MB/s":       "ENCLOSURE/PORT=RATE",
		"30MB/s =1MB/s":             "ENCLOSURE/PORT=RATE",
		"3MB/s l/p=1MB/s l/p=2MB/s": "two limits",
	} {
		if got, err := ParseLimits(strings.Fields(text)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q is %v, %v, want an error with %q", text, got, err, want)
		}
	}
}

func FuzzParseLimits(f *testing.F) {
	f.Add("30MB/s")
	f.Add("leaf-1/p3=1MB/s 2GB/s")
	f.Add("=/=1GB/s 1MB/s")
	f.Fuzz(func(t *testing.T, text string) {
		l, err := ParseLimits(strings.Fields(text))
		if err != nil {
			return
		}
		for e, rate := range l.Of {
			if rate < minLimit || rate > maxLimit || e.Enclosure == "" || e.Port == "" || l.Each == 0 {
				t.Errorf("%q has %d for %v, and %d for all", text, rate, e, l.Each)
			}
		}
		if l.Each != 0 && (l.Each < minLimit || l.Each > maxLimit) {
			t.Errorf("%q has %d for all", text, l.Each)
		}
	})
}

func TestALimitThatDoesNotFit(t *testing.T) {
	m := newManaged(t, twoSpines...)
	links := append(slices.Clone(m.links), cabled("host-1/eth0 swp/1")...)
	end := func(enclosure, port string) fabric.End { return fabric.End{Enclosure: enclosure, Port: port} }
	card := Config{Data: Data{Ports: []DataPort{{At: end("a", "hca0")}}}}
	for _, c := range []struct {
		name string
		Config
		of   Limits
		want string
	}{
		{"nothing to refuse", card, Limits{1, map[fabric.End]int64{end("leaf-1", "p1"): 1, end("b", "hca0"): 1}}, ""},
		{"no limit and no card", Config{QoS: true}, Limits{}, ""},
		{"no card", Config{}, Limits{Each: 1}, "no port of a card"},
		{"lanes", Config{Data: card.Data, QoS: true}, Limits{Each: 1}, "one lane"},
		{"a cable of Ethernet", card, Limits{1, map[fabric.End]int64{end("host-1", "eth0"): 1}}, "no cable of InfiniBand"},
		{"no cable", card, Limits{1, map[fabric.End]int64{end("leaf-1", "p9"): 1}}, "no cable of InfiniBand"},
		{"both ends", card, Limits{1, map[fabric.End]int64{end("leaf-1", "p1"): 1, end("a", "hca0"): 1}},
			"two ends of one cable"},
	} {
		err := cmp.Or(c.of.Check(c.Data, c.QoS), c.of.checkCables(m.topology, links))
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: it is %v, want %q", c.name, err, c.want)
		}
	}
}

// Who sets no limit pays nothing for it.
func TestNoLimitTakesNoMemory(t *testing.T) {
	m := newManaged(t, twoSpines...)
	h := &hub{plan: m.topology.newPlan(m.tables, m.links, m.tallies), cards: map[uint64]*member{}, at: map[*node]*member{},
		out: *newOutbox(), log: textLog(io.Discard)}
	addr := netip.MustParseAddrPort("127.0.0.1:1")
	for _, name := range []string{"a/hca0", "b/hca0"} {
		n := m.node(name)
		c := &member{port: port{n, 1}, guid: uint64(n.portGUID()), addr: addr, to: net.UDPAddrFromAddrPort(addr)}
		h.cards[c.guid], h.at[n] = c, c
	}
	card := h.cards[uint64(m.node("a/hca0").portGUID())]
	b := dataPacket(11, 10, 2, 4096, card.guid)
	b = append(make([]byte, 0, iblink.MaxSize+1), b...)
	send := func() {
		if !h.take(b, card.to) {
			t.Fatal("it is not on its way")
		}
		if d, ok := h.out.next(time.Time{}); !ok || &d.b[0] != &b[0] {
			t.Fatal("it is another one")
		}
		card.data = card.data[:0]
	}
	h.out.turns = make([]*flow, 0, 100000)
	card.data = make(flow, 0, 100000)
	if got := testing.AllocsPerRun(1000, send); got != 0 {
		t.Errorf("a packet takes %v allocations", got)
	}
}
