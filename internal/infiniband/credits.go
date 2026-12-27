// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"maps"
	"time"

	"github.com/sineferro/flightpath/internal/infiniband/wire"
)

// shortest is the least that the alarm is set to, so that not every packet wakes flightpath by itself.
const shortest = 50 * time.Microsecond

// limit is for cables with limits. All else here is only called with them, but for waits.
func (h *hub) limit(of Limits) (err error) {
	if h.alarm, err = newAlarm(); err != nil {
		return err
	}
	if h.clock, h.waited = h.fabric.clock, readStrain; h.clock == nil {
		began := time.Now()
		h.clock = func() int64 { return int64(time.Since(began)) }
	}
	h.limits = &limiter{limits: of, lines: map[port]*line{}, full: &h.out.full, arrive: h.arrive, spent: h.spend}
	h.witness.begin(0, 0, h.waited())
	return nil
}

// goOn does what is due when the alarm goes off, until that is closed.
func (h *hub) goOn() {
	for h.alarm.wait() == nil {
		h.atAlarm()
	}
}

func (h *hub) atAlarm() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.set = 0
	h.advance()
	h.setAlarm()
}

func (h *hub) advance() { h.limits.run(h.clock()) }

func (h *hub) setAlarm() {
	if len(h.limits.due) == 0 {
		return
	}
	now := h.clock()
	if at := max(h.limits.due[0].at, now+int64(shortest)); h.set == 0 || at < h.set {
		h.set = at
		h.alarm.set(time.Duration(at - now)) //nolint:errcheck // there is no such error for one that could be made
	}
}

// refit takes a new plan, and has the lines of the cards tell these what they may send.
func (h *hub) refit() {
	h.limits.fit(h.plan, h.links)
	for _, m := range h.cards {
		h.plan[m.port].line.left = func() { h.credit(m, false) }
	}
	h.setAlarm()
}

// arrive has a datagram go to the card at a port.
func (h *hub) arrive(at *end, l *load) (room bool) {
	to := h.at[at.node]
	if to == nil || !to.addr.IsValid() {
		h.spend(l.datagram)
		return true
	}
	return h.out.push(parcel{b: l.datagram, to: to.to, from: &h.cards[l.Port].data, last: l.last, left: h.limits.now})
}

// wrote is told when the last batch was sent, and how many datagrams that was.
func (h *hub) wrote(now int64, sent int) {
	worst := int64(0)
	h.witness.rest(now, false)
	for _, d := range h.sending[:sent] {
		worst = max(worst, h.witness.wrote(now, d))
	}
	if sent > 0 {
		h.limits.late = worst
	}
	h.advance() // the alarm stays as it is, as nothing new is due before what it is set to
}

// waits is of a card that keeps to its credits, and says what it has sent, so that what was lost on the way is no loss of them.
func (h *hub) waits(m *member, sent uint64) {
	m.waits, m.sent = true, sent
	h.credit(m, true)
}

// credit tells a card that waits how much it may have sent, if it asks or that is a good deal more than it knows.
func (h *hub) credit(m *member, asks bool) {
	if !m.waits {
		return
	}
	may := uint64(wire.NoLimit)
	if h.limits != nil {
		may = m.sent + room
		if e := h.plan[m.port]; e != nil {
			may -= uint64(e.line.queued) //nolint:gosec // it is a size
		}
		if !asks && int64(may-m.may) < room/4 { //nolint:gosec // it may be less, as a card says what it sent
			return
		}
	}
	m.may = may
	h.tell(m, wire.Count(wire.Credit, may, m.guid))
}

// lookAtLimits says what goes wrong for as long as it does, and ends it where nothing else would. It is told how long programs
// have waited for each processor.
func (h *hub) lookAtLimits(waited strain) {
	h.advance()
	if now := h.limits.now; now-h.witness.since >= int64(minPeriod) {
		used := h.witness.sent > 0
		if why := h.witness.look(now, waited, maps.Values(h.limits.lines)); why != "" && used && !h.witness.warned {
			h.witness.warned = true
			h.log.Warn("this computer does not keep up with the limits of the cables, so this period may not count", "why", why)
		}
	}
	for _, l := range h.limits.loosen() {
		h.log.Warn("packets waited in a circle, each for room that another one had, and those at one port are given up",
			"port", l.name())
	}
	for _, m := range h.cards {
		if e := h.plan[m.port]; e != nil && e.line.lost > 0 && !m.waits && !m.lossy {
			m.lossy = true
			h.log.Warn("a card cannot be told to wait, so some of its packets are lost where its cable is full", "card", m.name)
		}
	}
	h.setAlarm()
}

// lost is how many datagrams flightpath itself has lost.
func (h *hub) lost() uint64 { return h.past + h.unread + h.out.full + h.unsent.Load() }
