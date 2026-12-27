// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"cmp"
	"context"
	"fmt"
	"iter"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

// What a window may have and still count, and how much of a period may be in windows that do not. The first five were set on runs
// of a second on one computer, whose sums were then compared with what the queues give by themselves. The guide has the numbers.
// A window is no longer than that needs, or an hour would hide that half of it was lost. While flightpath is too slow, a job
// stands still at worst, so a hundredth of the time makes it a hundredth longer. That is well below what these find.
const (
	maxTardy   = .01  // of the datagrams, that were sent later than a full buffer takes to empty
	maxStarved = .012 // of the time, that a cable that was else in use had nothing because of flightpath
	inUse      = .95
	minRest    = .1 // of the time, that whoever sends had nothing to do
	maxStrain  = .5 // of the time, that programs waited for one processor
	minPeriod  = time.Second
	maxSpoiled = .01 // of the time
	calm       = 60  // windows in order, after which a bad one is news again
)

// witness sees whether flightpath kept to the limits. The hub's lock is its too.
type witness struct {
	began   int64
	lost    uint64 // when it began
	window         // that is open
	spoiled int64  // nanoseconds, in the windows that do not count
	blind   bool   // the computer did not say in one of them how long programs waited
	reasons [4]reason
	warned  bool // of what goes on, or did within calm windows
	good    int  // windows in a row

	restsSince int64
	rests      bool
}

// window is a part of a period.
type window struct {
	since       int64
	strain      strain // when it began
	sent, tardy int64
	most        int64 // that one was late
	rested      int64
}

// reason is why windows do not count, by the worst of them.
type reason struct {
	spoiled int64 // as in witness
	worst   float64
	text    string
}

// usage is how long programs ran on a processor, and how long they have waited for it, all together.
type usage struct{ ran, waited time.Duration }

// strain is how busy this computer has been.
type strain struct {
	each    []usage       // of its processors, nil where that is not said
	pressed time.Duration // in which a program waited for a processor, by the share of those in use on which one did
	presses bool          // whether that is said
}

func readStrain() (s strain) {
	pressure, _ := os.ReadFile("/proc/pressure/cpu") //nolint:errcheck // it is empty then
	if _, total, is := strings.Cut(strings.SplitN(string(pressure), "\n", 2)[0], "total="); is {
		us, err := strconv.ParseInt(total, 10, 64)
		s.pressed, s.presses = time.Duration(us)*time.Microsecond, err == nil
	}
	text, _ := os.ReadFile("/proc/schedstat") //nolint:errcheck // it is empty then
	for line := range strings.Lines(string(text)) {
		const ran, waited = 7, 8
		if words := strings.Fields(line); len(words) > waited && strings.HasPrefix(words[0], "cpu") {
			r, _ := strconv.ParseInt(words[ran], 10, 64)    //nolint:errcheck // the kernel writes it
			w, _ := strconv.ParseInt(words[waited], 10, 64) //nolint:errcheck // as above
			s.each = append(s.each, usage{time.Duration(r), time.Duration(w)})
		}
	}
	return s
}

// since is how much of the time programs waited for the processor that they waited for the longest, and which that is. Some
// kernels count minutes of waiting in a second for a processor that is idle, so two other figures bound it. Nobody waits for a
// processor but while another program runs on it. And one that was waited for all the time w counts in pressed by w times its
// part of all that ran, so at maxStrain that comes to its square.
func (s strain) since(was strain, took time.Duration) (part float64, worst int) {
	of := func(d time.Duration) float64 { return float64(d) / float64(took) }
	ran := time.Duration(0)
	for i, now := range s.each {
		busy, waited := now.ran-was.each[i].ran, now.waited-was.each[i].waited
		ran += busy
		if of(min(waited, busy)) > part {
			part, worst = of(min(waited, busy)), i
		}
	}
	if s.presses && was.presses && of(s.pressed-was.pressed)*of(ran) < maxStrain*maxStrain {
		return 0, 0
	}
	return part, worst
}

// begin is that of a period.
func (w *witness) begin(now int64, lost uint64, waited strain) {
	*w = witness{began: now, lost: lost, window: window{since: now, strain: waited}, rests: w.rests, restsSince: now}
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

// look judges the window that is open, and begins the next. It gives the first reason why the window does not count, "" if it
// does.
func (w *witness) look(now int64, waited strain, lines iter.Seq[*line]) (why string) {
	w.rest(now, w.rests)
	took := now - w.since
	of := func(part int64) float64 { return float64(part) / float64(max(took, 1)) }
	no := func(kind int, bads float64, format string, v ...any) {
		r, text := &w.reasons[kind], fmt.Sprintf(format, v...)
		if r.spoiled += took; bads > r.worst {
			r.worst, r.text = bads, text
		}
		why = cmp.Or(why, text)
	}
	if part := float64(w.tardy) / float64(max(w.sent, 1)); part > maxTardy {
		no(0, part, "flightpath sent %.1f%% of the packets later than a full buffer takes to empty, and one %v late", 100*part,
			time.Duration(w.most).Round(time.Microsecond))
	}
	starved, at := 0., (*line)(nil)
	for l := range lines {
		l.settle()
		busy, idle := float64(l.bytes-l.before.bytes)*float64(time.Second)/float64(l.rate), of(l.starved-l.before.starved)
		stopped := of(l.stopped - l.before.stopped)
		l.before = l.carried
		if idle > max(maxStarved, starved) && busy/float64(took)+stopped+idle > inUse {
			starved, at = idle, l
		}
	}
	if at != nil {
		no(1, starved, "the cable at %s had nothing to carry for %.1f%% of the time because flightpath was late", at.name(),
			100*starved)
	}
	if part := max(of(w.rested), 0); part < minRest {
		no(2, 1-part, "flightpath had only %.1f%% of the time to spare", 100*part)
	}
	if len(waited.each) == 0 || len(waited.each) != len(w.strain.each) {
		w.blind = true
	} else if part, worst := waited.since(w.strain, time.Duration(max(took, 1))); part > maxStrain {
		no(3, part, "programs on this computer waited for processor %d for %.0f%% of the time, and a guest may be one", worst,
			100*part)
	}
	if w.good++; why != "" {
		w.spoiled, w.good = w.spoiled+took, 0
	}
	w.warned = w.warned && w.good < calm
	w.window = window{since: now, strain: waited}
	return why
}

// judge says why the period does not count, or why nobody can tell. All its windows were looked at.
func (w *witness) judge(now int64, lost uint64, lines []*line) (verdict fabric.Verdict, why []string) {
	took := now - w.began
	no := func(format string, v ...any) { why = append(why, fmt.Sprintf(format, v...)) }
	// One lost packet can have a job wait for a time that its programs choose, so no number of them is a small one.
	if n := lost - w.lost; n > 0 {
		no("flightpath itself lost %d datagrams, as it could not take or send them in time", n)
	}
	sent, noRoom, most := false, int64(0), (*line)(nil)
	for _, l := range lines {
		sent = sent || l.packets > 0
		if noRoom += l.lost; l.lost > 0 && (most == nil || l.lost > most.lost) {
			most = l
		}
		if l.given > 0 {
			no("%d packets were given up at %s, as they waited in a circle in which each had the room that another one needed: "+
				"another routing engine may have no such circle", l.given, l.name())
		}
	}
	if noRoom > 0 {
		no("%d packets of cards were lost where their cable was full, most of them at %s: a card that cannot be told to wait "+
			"sends on, and what its programs do then depends on how they send again", noRoom, most.name())
	}
	short := took < int64(minPeriod)
	if part := float64(w.spoiled) / float64(max(took, 1)); part > maxSpoiled && !short {
		for _, r := range w.reasons {
			switch {
			case r.spoiled == took:
				no("%s", r.text)
			case r.spoiled > 0:
				no("in %.1f s of %.1f s, and this is the worst: %s", time.Duration(r.spoiled).Seconds(),
					time.Duration(took).Seconds(), r.text)
			}
		}
	}
	switch {
	case len(why) > 0:
		return fabric.NotKept, why
	case short:
		no("a period of less than %v is too short to tell", minPeriod)
	case !sent:
		no("no card sent anything")
	case w.blind:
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
	waited := h.waited()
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
	h.witness.look(now, waited, slices.Values(lines))
	took := float64(max(now-h.witness.began, 1))
	p := fabric.Period{Seconds: float64(now-h.witness.began) / float64(time.Second), Spoiled: float64(h.witness.spoiled) / took,
		Cables: []fabric.Carried{}}
	p.Verdict, p.Because = h.witness.judge(now, h.lost(), lines)
	for _, l := range lines {
		if c := l.carried; c.packets+c.lost+c.stopped > 0 {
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
		l.carried, l.before = carried{}, carried{}
	}
	h.witness.begin(now, h.lost(), waited)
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
