// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

// What a period may have and still count. These were set on runs of one computer, whose sums were then compared with what the
// queues give by themselves. The guide has the numbers.
const (
	maxTardy   = .01  // of the datagrams, that were sent later than a full buffer takes to empty
	maxStarved = .012 // of the time, that a cable that was else in use had nothing because of flightpath
	inUse      = .95
	minRest    = .1 // of the time, that whoever sends had nothing to do
	maxStrain  = .5 // of the time, that programs waited for one processor
	minPeriod  = time.Second
)

// witness sees whether flightpath kept to the limits. The hub's lock is its too.
type witness struct {
	read        func() ([]time.Duration, error)
	began       int64
	strain      []time.Duration // when it began
	lost        uint64
	sent, tardy int64
	most        int64 // that one was late
	rested      int64
	restsSince  int64
	rests       bool
}

// strain is how long programs have waited for each processor of this computer, all together.
func strain() (all []time.Duration, err error) {
	text, err := os.ReadFile("/proc/schedstat")
	for line := range strings.Lines(string(text)) {
		const waited = 8
		if words := strings.Fields(line); len(words) > waited && strings.HasPrefix(words[0], "cpu") {
			n, _ := strconv.ParseInt(words[waited], 10, 64) //nolint:errcheck // the kernel writes it
			all = append(all, time.Duration(n))
		}
	}
	if err == nil && len(all) == 0 {
		err = fmt.Errorf("/proc/schedstat has no processor")
	}
	return all, err
}

// begin is that of a period.
func (w *witness) begin(now int64, lost uint64) {
	all, _ := w.read() //nolint:errcheck // without it, the end tells so
	*w = witness{read: w.read, began: now, strain: all, lost: lost, rests: w.rests, restsSince: now}
}

// rest is told whether there is nothing to send now.
func (w *witness) rest(now int64, rests bool) {
	if w.rests {
		w.rested += now - w.restsSince
	}
	w.rests, w.restsSince = rests, now
}

// wrote is told of a datagram that is sent now, and gives how late that is.
func (w *witness) wrote(now int64, d parcel) int64 {
	if d.last == nil {
		return 0
	}
	late := now - d.left
	w.sent++
	w.most = max(w.most, late)
	if late > d.last.empties() {
		w.tardy++
	}
	return late
}

// empties is how long a full buffer takes to.
func (l *line) empties() int64 { return room * int64(time.Second) / l.rate }

// judge says why the period does not count, or why nobody can tell.
func (w *witness) judge(now int64, lost uint64, lines []*line) (verdict fabric.Verdict, why []string) {
	took := now - w.began
	of := func(part int64) float64 { return float64(part) / float64(max(took, 1)) }
	no := func(format string, v ...any) { why = append(why, fmt.Sprintf(format, v...)) }
	if took < int64(minPeriod) && !slices.ContainsFunc(lines, func(l *line) bool { return l.given > 0 }) {
		no("a period of less than %v is too short to tell", minPeriod)
		return fabric.CannotTell, why
	}
	if n := lost - w.lost; n > 0 {
		no("flightpath itself lost %d datagrams, as it could not take or send them in time", n)
	}
	if part := float64(w.tardy) / float64(max(w.sent, 1)); part > maxTardy {
		no("flightpath sent %.1f%% of the packets later than a full buffer takes to empty, and one %v late", 100*part,
			time.Duration(w.most).Round(time.Microsecond))
	}
	for _, l := range lines {
		busy := l.bytes * int64(time.Second) / l.rate
		if of(l.starved) > maxStarved && of(busy+l.starved+l.stopped) > inUse {
			no("the cable at %s had nothing to carry for %.1f%% of the time because flightpath was late", l.name(),
				100*of(l.starved))
		}
		if l.given > 0 {
			no("%d packets were given up at %s, as they waited in a circle in which each had the room that another one needed: "+
				"another routing engine may have no such circle", l.given, l.name())
		}
	}
	if part := of(w.rested); part < minRest {
		no("flightpath had only %.1f%% of the time to spare", 100*max(part, 0))
	}
	all, err := w.read()
	if err == nil && len(all) == len(w.strain) {
		worst := 0
		for i := range all {
			if all[i]-w.strain[i] > all[worst]-w.strain[worst] {
				worst = i
			}
		}
		if part := of(int64(all[worst] - w.strain[worst])); part > maxStrain {
			no("programs on this computer waited for processor %d for %.0f%% of the time, all together, and a guest may be one",
				worst,
				100*part)
		}
	}
	switch sent := slices.ContainsFunc(lines, func(l *line) bool { return l.packets > 0 }); {
	case len(why) > 0:
		return fabric.NotKept, why
	case !sent:
		no("no card sent anything")
	case err != nil || len(all) != len(w.strain):
		no("this computer does not say how long programs waited for a processor, so guests may have lacked one")
	default:
		return fabric.Kept, nil
	}
	return fabric.CannotTell, why
}

func (l *line) name() string {
	if l.end.isSwitch {
		return fmt.Sprintf("%s/%d", l.end.name, l.end.number)
	}
	return l.end.name
}

// period ends one, and begins the next.
func (h *hub) period() fabric.Period {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.advance()
	r, now := h.limits, h.limits.now
	lines := slices.SortedFunc(func(yield func(*line) bool) {
		for _, l := range r.lines {
			if l.end.other != nil && !yield(l) {
				return
			}
		}
	}, func(a, b *line) int { return cmp.Or(a.end.link-b.end.link, compareEnds(a.at(h.links), b.at(h.links))) })
	for _, l := range lines {
		l.settle()
	}
	h.witness.rest(now, h.witness.rests)
	p := fabric.Period{Seconds: float64(now-h.witness.began) / float64(time.Second), Cables: []fabric.Carried{}}
	p.Verdict, p.Because = h.witness.judge(now, h.lost(), lines)
	for _, l := range lines {
		if c := l.carried; c.packets+c.lost+c.stopped > 0 {
			took := float64(max(now-h.witness.began, 1))
			p.Cables = append(p.Cables, fabric.Carried{From: l.at(h.links), To: l.end.other.line.at(h.links), Limit: l.rate,
				Bytes: c.bytes, Packets: c.packets, Share: float64(c.bytes) * float64(time.Second) / float64(l.rate) / took,
				Waited: float64(c.stopped) / took, Lost: c.lost + c.given})
		}
	}
	for _, m := range h.cards {
		if e := h.plan[m.port]; e != nil && !m.waits && e.line.lost > 0 {
			p.CannotWait = append(p.CannotWait, e.line.at(h.links))
		}
	}
	slices.SortFunc(p.CannotWait, compareEnds)
	for _, l := range lines {
		l.carried = carried{}
	}
	h.witness.begin(now, h.lost())
	return p
}

// at is the port by the site's name of it.
func (l *line) at(links []fabric.Link) fabric.End {
	of := links[l.end.link]
	if l.end.first {
		return of.A
	}
	return of.B
}

// Period ends the period since the last call, or since the network is up, and begins the next. It is for a fabric with limits
// that Serve has brought up.
func (f *Fabric) Period(ctx context.Context) (p fabric.Period, err error) {
	var all fabric.Period // which Serve may still write after ctx has ended
	if err := f.act(ctx, func(k *restarter) (refused, broken error) { all = k.hub.period(); return nil, nil }); err != nil {
		return p, err
	}
	return all, nil
}
