// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"errors"
	"io"
	"log/slog"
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
		strain      []time.Duration
		err         error
	}
	part := func(of float64) int64 { return int64(of * float64(took)) }
	for _, c := range []struct {
		name    string
		change  func(*state)
		verdict fabric.Verdict
		says    string
	}{
		{"in order", func(*state) {}, fabric.Kept, ""},
		{"it lost one", func(s *state) { s.lost++ }, fabric.NotKept, "lost 1 datagrams"},
		{"late", func(s *state) { s.tardy, s.most = 11, 12345678 }, fabric.NotKept,
			"1.1% of the packets later than a full buffer"},
		{"late, a few", func(s *state) { s.tardy = 10 }, fabric.Kept, ""},
		{"nothing to carry", func(s *state) { s.full.bytes -= aLimit / 5; s.full.starved = part(.02) }, fabric.NotKept,
			"leaf-1/3 had nothing"},
		{"nothing to carry on a cable that is not full", func(s *state) { s.full.bytes /= 2; s.full.starved = part(.02) },
			fabric.Kept, ""},
		{"nothing to carry between waits", func(s *state) { s.waits.starved = part(.02); s.waits.stopped -= part(.02) },
			fabric.NotKept,
			"a/hca0 had nothing"},
		{"no rest", func(s *state) { s.rested = part(.09) }, fabric.NotKept, "only 9.0% of the time to spare"},
		{"guests that lack a processor", func(s *state) { s.strain[1] += 5100 * time.Millisecond }, fabric.NotKept,
			"processor 1 for 51%"},
		{"guests that wait a little", func(s *state) { s.strain[1] += 4900 * time.Millisecond }, fabric.Kept, ""},
		{"a circle", func(s *state) { s.waits.given = 3 }, fabric.NotKept, "3 packets were given up at a/hca0"},
		{"nothing sent", func(s *state) { s.full.packets, s.waits.packets = 0, 0 }, fabric.CannotTell, "no card sent"},
		{"short, and a computer that is busy", func(s *state) { s.began = took - int64(minPeriod) + 1; s.rested = 0 },
			fabric.CannotTell, "too short"},
		{"a computer that does not say", func(s *state) { s.err = errors.New("no such file") }, fabric.CannotTell,
			"does not say"},
		{"one that did not when it began", func(s *state) { s.witness.strain = nil }, fabric.CannotTell, "does not say"},
		{"one that does not say, and is late", func(s *state) { s.err = errors.New("none"); s.tardy = 500 }, fabric.NotKept,
			"50.0%"},
	} {
		n := newLimited(t, Limits{Each: aLimit}, twoSpines...)
		s := &state{full: n.at("leaf-1", 3), waits: n.at("a", 1), now: took, lost: 7, strain: []time.Duration{time.Hour,
			time.Hour}}
		s.witness = &witness{read: func() ([]time.Duration, error) { return s.strain, s.err },
			strain: []time.Duration{time.Hour, time.Hour},
			lost:   7, sent: 1000, rested: part(.5)}
		s.full.carried = carried{packets: 100, bytes: aLimit * 10}
		s.waits.carried = carried{packets: 25, bytes: aLimit * 10 / 4, stopped: part(.75)}
		c.change(s)
		verdict, because := s.judge(s.now, s.lost, []*line{s.full, s.waits})
		text := strings.Join(because, "\n")
		if verdict != c.verdict || !strings.Contains(text, c.says) || (len(because) == 0) != (c.verdict == fabric.Kept) ||
			len(because) > 1 {
			t.Errorf("%s: it is %s, %q, want %s, %q", c.name, verdict, text, c.verdict, c.says)
		}
	}
}

func TestWitnessOfTheWriter(t *testing.T) {
	n := newLimited(t, Limits{Each: aLimit}, twoSpines...)
	l := n.at("c", 1)
	w := witness{read: func() ([]time.Duration, error) { return nil, nil }}
	w.begin(100, 0)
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
	if w.begin(500, 0); w.rested != 0 || !w.rests || w.sent != 0 {
		t.Errorf("a new period has %+v", w)
	}
}
