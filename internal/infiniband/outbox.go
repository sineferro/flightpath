// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"container/heap"
	"net"
	"time"
)

const (
	maxQueued = 8192
	maxLate   = 1 << 16
	maxHeld   = 64 << 20 // bytes of what is late
)

// outbox is what waits to be sent to cards. The hub's lock is its too.
type outbox struct {
	first  []parcel // of management, which goes before data
	turns  []*flow  // that have something, in the order that they get on
	queued int      // parcels, of all flows
	late   byDue
	held   int           // bytes in late
	number uint64        // of parcels that were late
	full   uint64        // parcels that had no room
	ready  chan struct{} // there may be something to send
}

// flow is the data from one card, in its order.
type flow []parcel

// parcel is on its way to a card.
type parcel struct {
	b      []byte
	to     *net.UDPAddr
	from   *flow
	due    time.Time
	number uint64
	last   *line // that it came by, where cables have a limit
	left   int64 // that, by the time of the limiter
}

func (o *outbox) wake() {
	select {
	case o.ready <- struct{}{}:
	default:
	}
}

func (o *outbox) manage(b []byte, to *net.UDPAddr) {
	if len(o.first) >= maxQueued {
		o.full++
		return
	}
	o.first = append(o.first, parcel{b: b, to: to})
	o.wake()
}

// push says whether there is room. A flow may have as much as is still free, so that one that floods leaves room for others.
func (o *outbox) push(d parcel) bool {
	switch {
	case d.due.IsZero() && len(*d.from) < maxQueued-o.queued:
		o.line(d)
	case !d.due.IsZero() && len(o.late) < maxLate && o.held+len(d.b) <= maxHeld:
		o.number++
		d.number = o.number
		o.held += len(d.b)
		heap.Push(&o.late, d)
	default:
		o.full++
		return false
	}
	o.wake()
	return true
}

func (o *outbox) line(d parcel) {
	if len(*d.from) == 0 {
		o.turns = append(o.turns, d.from)
	}
	*d.from = append(*d.from, d)
	o.queued++
}

// next is what is to be sent now, if there is anything.
func (o *outbox) next(now time.Time) (d parcel, ok bool) {
	for len(o.late) > 0 && !o.late[0].due.After(now) {
		d := heap.Pop(&o.late).(parcel)
		o.held -= len(d.b)
		o.line(d)
	}
	if len(o.first) > 0 {
		return pop(&o.first), true
	}
	if len(o.turns) == 0 {
		return parcel{}, false
	}
	from := pop(&o.turns)
	o.queued--
	if d = pop((*[]parcel)(from)); len(*from) > 0 {
		o.turns = append(o.turns, from)
	}
	return d, true
}

func pop[T any](q *[]T) T {
	first := (*q)[0]
	clear((*q)[:1])
	*q = (*q)[1:]
	return first
}

// byDue is a heap. What is due at once stays in its order.
type byDue []parcel

func (q byDue) Len() int { return len(q) }
func (q byDue) Less(i, j int) bool {
	return q[i].due.Before(q[j].due) || q[i].due.Equal(q[j].due) && q[i].number < q[j].number
}
func (q byDue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *byDue) Push(d any)   { *q = append(*q, d.(parcel)) }
func (q *byDue) Pop() any {
	last := len(*q) - 1
	d := (*q)[last]
	(*q)[last] = parcel{}
	*q = (*q)[:last]
	return d
}
