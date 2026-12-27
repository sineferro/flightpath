// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

func textLog(to io.Writer) *slog.Logger { return slog.New(slog.NewTextHandler(to, nil)) }

// A period of ten seconds with one cable that is full and one that waits, in which one thing at a time is not in order.
func TestWitness(t *testing.T) {
	const took = 10 * aSecond
	type state struct {
		*witness
		full, waits *line
		now         int64
		lost        uint64
		waited      strain
	}
	part := func(of float64) int64 { return int64(of * float64(took)) }
	for _, c := range []struct {
		name    string
		change  func(*state)
		verdict fabric.Verdict
		says    string
		spoiled bool
	}{
		{"in order", func(*state) {}, fabric.Kept, "", false},
		{"it lost one", func(s *state) { s.lost++ }, fabric.NotKept, "lost 1 datagrams", false},
		{"late", func(s *state) { s.tardy, s.most = 11, 12345678 }, fabric.NotKept,
			"1.1% of the packets later than a full buffer takes to empty, and one 12.346ms late", true},
		{"late, a few", func(s *state) { s.tardy = 10 }, fabric.Kept, "", false},
		{"nothing to carry", func(s *state) { s.full.bytes -= aLimit / 5; s.full.starved = part(.02) }, fabric.NotKept,
			"leaf-1/3 had nothing to carry for 2.0%", true},
		{"nothing to carry on a cable that is not full", func(s *state) { s.full.bytes /= 2; s.full.starved = part(.02) },
			fabric.Kept, "", false},
		{"nothing to carry between waits", func(s *state) { s.waits.starved = part(.02); s.waits.stopped -= part(.02) },
			fabric.NotKept, "a/hca0 had nothing", true},
		{"nothing to carry before a wait that goes on", func(s *state) {
			s.waits.starved, s.waits.stopped, s.waits.stuck, s.waits.since = part(.02), 0, true, part(.27)
			s.waits.of.now = took
		}, fabric.NotKept, "a/hca0 had nothing", true},
		{"nothing to carry on two", func(s *state) { s.full.starved, s.waits.starved = part(.02), part(.03) }, fabric.NotKept,
			"a/hca0 had nothing to carry for 3.0%", true},
		{"no rest", func(s *state) { s.rested = part(.09) }, fabric.NotKept, "only 9.0% of the time to spare", true},
		{"guests that lack a processor", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 9*time.Second, time.Hour + 5100*time.Millisecond}
		}, fabric.NotKept, "processor 1 for 51%", true},
		{"guests that wait by the dozen", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 6*time.Second, time.Hour + time.Minute}
		}, fabric.NotKept, "processor 1 for 60%", true},
		{"a wait that cannot be, as the processor was idle", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 200*time.Millisecond, 2 * time.Hour}
		}, fabric.Kept, "", false},
		{"a wait that the pressure has too", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 9*time.Second, time.Hour + 9*time.Second}
			s.strain.presses, s.waited.presses, s.waited.pressed = true, true, 2800*time.Millisecond
		}, fabric.NotKept, "processor 1 for 90%", true},
		{"a wait that the pressure has not", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 9*time.Second, time.Hour + 9*time.Second}
			s.strain.presses, s.waited.presses, s.waited.pressed = true, true, 2700*time.Millisecond
		}, fabric.Kept, "", false},
		{"a pressure that was not said when it began", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 9*time.Second, time.Hour + 9*time.Second}
			s.waited.presses = true
		}, fabric.NotKept, "processor 1 for 90%", true},
		{"guests that wait a little", func(s *state) {
			s.waited.each[1] = usage{time.Hour + 9*time.Second, time.Hour + 4900*time.Millisecond}
		}, fabric.Kept, "", false},
		{"a circle", func(s *state) { s.waits.given = 3 }, fabric.NotKept, "3 packets were given up at a/hca0", false},
		{"cards that cannot wait", func(s *state) { s.waits.lost, s.full.lost = 1, 3 }, fabric.NotKept,
			"4 packets of cards were lost where their cable was full, most of them at leaf-1/3", false},
		{"nothing sent", func(s *state) { s.full.packets, s.waits.packets = 0, 0 }, fabric.CannotTell, "no card sent", false},
		{"short, and a computer that is busy", func(s *state) { s.began, s.since = took-aSecond+1, took-aSecond+1; s.rested = 0 },
			fabric.CannotTell, "too short", true},
		{"a computer that does not say", func(s *state) { s.waited = strain{} }, fabric.CannotTell, "does not say", false},
		{"one that did not when it began", func(s *state) { s.strain = strain{} }, fabric.CannotTell, "does not say", false},
		{"one that does not say, and is late", func(s *state) { s.waited = strain{}; s.tardy = 500 }, fabric.NotKept,
			"50.0%", true},
	} {
		n := newLimited(t, Limits{Each: aLimit}, twoSpines...)
		s := &state{full: n.at("leaf-1", 3), waits: n.at("a", 1), now: took, lost: 7,
			waited: strain{each: []usage{{time.Hour, time.Hour}, {time.Hour, time.Hour}}}, witness: &witness{lost: 7,
				window: window{strain: strain{each: []usage{{time.Hour, time.Hour}, {time.Hour, time.Hour}}}, sent: 1000,
					rested: part(.5)}}}
		s.full.carried = carried{packets: 100, bytes: aLimit * 10}
		s.waits.carried = carried{packets: 25, bytes: aLimit * 10 / 4, stopped: part(.75)}
		c.change(s)
		lines := []*line{s.full, s.waits}
		s.look(s.now, s.waited, slices.Values(lines))
		verdict, because := s.judge(s.now, s.lost, lines)
		text := strings.Join(because, "\n")
		if verdict != c.verdict || !strings.Contains(text, c.says) || (len(because) == 0) != (c.verdict == fabric.Kept) ||
			len(because) > 1 || (s.spoiled > 0) != c.spoiled {
			t.Errorf("%s: it is %s, %q, with %d spoiled, want %s, %q", c.name, verdict, text, s.spoiled, c.verdict, c.says)
		}
	}
}

// A long time in order does not hide a short one that was not.
func TestWitnessOfALongPeriod(t *testing.T) {
	for _, c := range []struct {
		name        string
		windows     int
		late, stuck func(i int) bool // stuck is the programs, and the cable has nothing to carry then
		verdict     fabric.Verdict
		says        []string
	}{
		{"half of an hour", 3600, func(i int) bool { return i >= 60 && i < 1800 }, nil, fabric.NotKept,
			[]string{"in 1740.0 s of 3600.0 s, and this is the worst: flightpath sent 90.0% of the packets"}},
		{"one second of a few", 10, func(i int) bool { return i == 4 }, nil, fabric.NotKept, []string{"in 1.0 s of 10.0 s"}},
		{"one second of a hundred", 100, func(i int) bool { return i == 4 }, nil, fabric.Kept, nil},
		{"two of a hundred", 100, func(i int) bool { return i == 4 || i == 5 }, nil, fabric.NotKept, []string{"in 2.0 s of"}},
		{"for three reasons", 100, func(i int) bool { return i < 3 }, func(i int) bool { return i < 2 }, fabric.NotKept,
			[]string{"in 3.0 s of", "in 2.0 s of 100.0 s, and this is the worst: the cable at a/hca0", "in 2.0 s of 100.0 s, " +
				"and this is the worst: programs on this computer waited for processor 0 for 70%"}},
	} {
		n := newLimited(t, Limits{Each: aLimit}, twoSpines...)
		l, w, waited, spoiled := n.at("a", 1), witness{rests: true}, strain{each: []usage{{1, 1}}}, 0
		w.begin(0, 0, waited)
		for i := range c.windows {
			w.sent, l.packets, l.bytes = 100, l.packets+100, l.bytes+aLimit
			if c.late(i) {
				w.tardy = int64(90 - i%2)
				spoiled++
			}
			waited.each = slices.Clone(waited.each)
			if c.stuck != nil && c.stuck(i) {
				stuck := time.Duration(6+i) * time.Second / 10
				waited.each[0] = usage{waited.each[0].ran + stuck, waited.each[0].waited + stuck}
				l.starved += aSecond / 50
			}
			w.look(int64(i+1)*aSecond, waited, slices.Values([]*line{l}))
		}
		verdict, because := w.judge(int64(c.windows)*aSecond, 0, []*line{l})
		if verdict != c.verdict || len(because) != len(c.says) || w.spoiled != int64(spoiled)*aSecond {
			t.Errorf("%s: it is %s, %q, with %d spoiled", c.name, verdict, because, w.spoiled)
			continue
		}
		for i, want := range c.says {
			if !strings.Contains(because[i], want) {
				t.Errorf("%s: it says %q, want %q", c.name, because[i], want)
			}
		}
	}
}

func TestWitnessOfTheWriter(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...)
	l := n.at("c", 1)
	w := witness{}
	w.begin(100, 0, strain{})
	if late := w.wrote(l.empties()+50, parcel{last: l, left: 50}); late != l.empties() || w.tardy != 0 || w.sent != 1 {
		t.Errorf("one is %d late, and %d are said to be", late, w.tardy)
	}
	w.wrote(l.empties()+51, parcel{last: l, left: 50})
	if w.wrote(1<<40, parcel{}); w.tardy != 1 || w.sent != 2 || w.most != l.empties()+1 {
		t.Errorf("%d of %d are late, and one by %d", w.tardy, w.sent, w.most)
	}
	w.rest(200, true)
	w.rest(300, false)
	w.rest(400, true)
	w.rest(450, true)
	if w.rested != 150 {
		t.Errorf("it rested for %d", w.rested)
	}
	if w.begin(500, 0, strain{}); w.rested != 0 || !w.rests || w.sent != 0 {
		t.Errorf("a new period has %+v", w)
	}
}
