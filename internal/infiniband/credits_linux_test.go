// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
	"github.com/sineferro/flightpath/internal/standin"
)

const sentText = 4 * 72 // bytes of a packet of aCard.send

// newSlowLab is one with a limit, whose cables go by a clock that stands.
func newSlowLab(t *testing.T) (*lab, *atomic.Int64) {
	t.Helper()
	now := new(atomic.Int64)
	return newLab(t, func(l *lab) {
		driven(l)
		l.fabric.Limits, l.fabric.clock = Limits{Each: aLimit}, now.Load
	}), now
}

// says has the card say what it has sent, and gives what it may have sent.
func (c *aCard) says(sent uint64) uint64 {
	c.Helper()
	c.mu.Lock()
	before := c.credits
	c.waits = true
	c.mu.Unlock()
	c.conn.Write(wire.Count(wire.Waits, sent, c.guid))
	c.until("it is told of its credits", func() bool { return c.credits > before })
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.may
}

func (l *lab) goOn(now *atomic.Int64, by time.Duration) {
	now.Add(int64(by))
	l.hub.atAlarm()
}

func TestCreditsOfACard(t *testing.T) {
	l, now := newSlowLab(t)
	a := l.active("a/hca0")
	if got := a.says(1000); got != 1000+room {
		t.Fatalf("with nothing on its way it may have sent %d", got)
	}
	const packets = 200 // of which one is on the cable at once
	for range packets {
		a.send(12, "one")
	}
	sent := uint64(1000 + packets*sentText)
	if got, want := a.says(sent), sent+room-(packets-1)*sentText; got != want {
		t.Fatalf("with all but one waiting it may have sent %d, want %d", got, want)
	}
	// It is told of the rest without asking, but for less than a quarter of the buffer.
	l.goOn(now, time.Second)
	a.until("it is told that there is room", func() bool { return a.may > sent+room*3/4 })
	// What is lost on the way to flightpath, as far as the card says that it has sent it, takes no room.
	if got := a.says(sent + 5000); got != sent+5000+room {
		t.Errorf("after a loss it may have sent %d, want %d", got, sent+5000+room)
	}
	// Nor does what waits when the cable is pulled.
	for range packets {
		a.send(12, "two")
	}
	sent += 5000 + packets*sentText
	a.says(sent)
	links := slices.Clone(l.links)
	links[0].Up = false
	l.hub.follow(nil, links)
	a.until("it is told that nothing waits", func() bool { return a.may == sent+room })
	// A card that begins anew is one that cannot wait, until it says otherwise.
	a.connect()
	l.active("b/hca0").says(0) // is read after that
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	if m := l.hub.cards[a.guid]; m.waits {
		t.Error("it is still said to wait")
	}
}

func TestCreditsWithoutALimit(t *testing.T) {
	if got := newLab(t, nil).active("a/hca0").says(5); got != wire.NoLimit {
		t.Errorf("it may have sent %x", got)
	}
}

func TestACardThatCannotWaitIsNamed(t *testing.T) {
	l, now := newSlowLab(t)
	a, b := l.active("a/hca0"), l.active("b/hca0")
	b.says(0)
	l.hub.period()
	const packets = 1000 // there is room for less than half
	for _, c := range []*aCard{a, b} {
		for range packets {
			c.send(12, "one")
		}
	}
	a.connect() // is read after them
	a.says(0)
	b.says(0)
	l.hub.mu.Lock()
	l.hub.cards[a.guid].waits = false // as of a card that did not say so
	l.hub.mu.Unlock()
	l.ticksUntil("cannot be told to wait", "card=a/hca0")
	if len(l.log.lines("cannot be told", "b/hca0")) > 0 {
		t.Error("one that waits is named too")
	}
	l.goOn(now, 2*time.Second)
	p := l.hub.period()
	if want := []fabric.End{{Enclosure: "a", Port: "hca0"}}; !slices.Equal(p.CannotWait, want) || p.Verdict != fabric.NotKept {
		t.Errorf("%v cannot wait, and the period is %s", p.CannotWait, p.Verdict)
	}
	const waiting = room/sentText + 1
	i := slices.IndexFunc(p.Cables, func(c fabric.Carried) bool { return c.From.Enclosure == "a" })
	if c := p.Cables[i]; c.To != (fabric.End{Enclosure: "leaf-1", Port: "p1"}) || c.Limit != aLimit || c.Packets != waiting ||
		c.Bytes != waiting*sentText || c.Lost != packets-waiting || !near(c.Share, float64(waiting*sentText)/2/aLimit, 1e-9) {
		t.Errorf("its cable did %+v, want %d packets", c, waiting)
	}
	if p.Seconds != 2 {
		t.Errorf("it was %v seconds", p.Seconds)
	}
	if again := l.hub.period(); len(again.Cables) != 0 || len(again.CannotWait) != 0 || again.Seconds != 0 {
		t.Errorf("the next one begins with %+v", again)
	}
}

// The writer and the timer do it all by themselves too.
func TestCardsSendWithALimit(t *testing.T) {
	l := newLab(t, func(l *lab) { l.fabric.Limits = Limits{Each: 1_000_000_000} })
	a, c := l.active("a/hca0"), l.active("c/hca0")
	for range 100 {
		a.send(12, "one")
	}
	for range 100 {
		c.gets("one")
	}
	a.send(10, "to itself")
	a.gets("to itself")
}

func TestTheAlarmIsNotPutOff(t *testing.T) {
	a, err := newAlarm()
	if err != nil {
		t.Fatal(err)
	}
	now := int64(0)
	h := &hub{limits: &limiter{}, alarm: a, clock: func() int64 { return now }}
	h.setAlarm()
	if h.set != 0 {
		t.Error("it is set for nothing")
	}
	h.limits.push(event{at: 10})
	h.setAlarm()
	now = int64(shortest) - 1
	h.setAlarm()
	if h.set != int64(shortest) {
		t.Errorf("it is set to %d", h.set)
	}
	if err := a.wait(); err != nil {
		t.Error(err)
	}
	a.close()
	if a.wait() == nil {
		t.Error("it goes off after its end")
	}
}

// Nothing else has a packet go on where no datagram comes and none is sent.
func TestTheAlarmHasPacketsGoOn(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...).bySpine(false)
	a, err := newAlarm()
	if err != nil {
		t.Fatal(err)
	}
	now, there := new(atomic.Int64), make(chan struct{})
	n.arrive = func(*end, *load) bool { close(there); return true }
	h := &hub{limits: n.limiter, alarm: a, clock: func() int64 { return now.Add(aSecond) }}
	h.mu.Lock()
	n.sends("ac", words)
	h.setAlarm()
	h.mu.Unlock()
	over := make(chan struct{})
	go func() { defer close(over); h.goOn() }()
	standin.Wait(t, "the packet", there)
	a.close()
	standin.Wait(t, "the end", over)
}

// Whoever measures hears of a slow computer at once, and once in each period.
func TestASlowComputerIsSaid(t *testing.T) {
	n, log := newLimited(t, Limits{Each: aLimit}, twoSpines...), &strings.Builder{}
	a, err := newAlarm()
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	now := int64(0)
	h := &hub{limits: n.limiter, plan: n.plan, links: n.links, alarm: a, clock: func() int64 { return now }, log: textLog(log),
		waited: func() strain { return strain{} }}
	window := func(sent, tardy int64, warnings int) {
		t.Helper()
		now += int64(minPeriod)
		h.witness.rest(now, true) // it had nothing to do all the time
		h.witness.sent, h.witness.tardy = sent, tardy
		h.lookAtLimits(strain{})
		if got := strings.Count(log.String(), "level=WARN msg=\"this computer does not keep up"); got != warnings {
			t.Errorf("after %v it has warned %d times, not %d: %s", time.Duration(now), got, warnings, log)
		}
	}
	h.witness.rest(0, true)
	window(100, 0, 0)
	window(100, 90, 1)
	window(100, 90, 1)
	if !strings.Contains(log.String(), "90.0% of the packets later") {
		t.Errorf("the log has no reason: %s", log)
	}
	h.period()
	window(100, 90, 2)
	for range calm - 1 {
		window(100, 0, 2)
	}
	window(100, 90, 2)
	for range calm {
		window(100, 0, 2)
	}
	window(100, 90, 3)
	h.period()
	h.witness.rest(now, false) // a computer that is busy while nobody sends
	now += int64(minPeriod)
	h.lookAtLimits(strain{})
	if h.witness.spoiled == 0 || strings.Count(log.String(), "does not keep up") != 3 {
		t.Errorf("with nothing sent %d are spoiled, and the log has %s", h.witness.spoiled, log)
	}
}

func TestACircleIsSaid(t *testing.T) {
	n := newRing(t)
	n.sending(1000, "ad", "ba", "cb", "dc")
	n.drain()
	for _, card := range "abcd" {
		n.at(string(card), 1).left = nil
	}
	log := &strings.Builder{}
	a, err := newAlarm()
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	h := &hub{limits: n.limiter, plan: n.plan, links: n.links, alarm: a, clock: func() int64 { return n.now }, log: textLog(log),
		waited: readStrain}
	h.lookAtLimits(strain{})
	if h.set == 0 {
		t.Error("nothing has those go on that found room")
	}
	if !strings.Contains(log.String(), "waited in a circle") || !strings.Contains(log.String(), "port=s") {
		t.Errorf("the log has %q", log)
	}
	n.links[4].Up, h.set = false, 0
	h.refit()
	if h.set == 0 {
		t.Error("nothing has those go on that found room when a cable was pulled")
	}
	if p := h.period(); p.Verdict != fabric.NotKept || !strings.Contains(strings.Join(p.Because, " "), "waited in a circle") {
		t.Errorf("the period is %s, %q", p.Verdict, p.Because)
	}
}
