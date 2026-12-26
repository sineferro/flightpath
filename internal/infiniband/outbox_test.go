// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"net"
	"testing"
	"time"
)

func newOutbox() *outbox { return &outbox{ready: make(chan struct{}, 1)} }

// sent is all that is to be sent at a time, by its first byte.
func (o *outbox) sent(at time.Time) (all string) {
	for {
		d, ok := o.next(at)
		if !ok {
			return all
		}
		all += string(d.b[:1])
	}
}

func TestOutboxTurns(t *testing.T) {
	o, floods, modest := newOutbox(), new(flow), new(flow)
	for _, b := range []string{"1", "2", "3"} {
		o.push(parcel{b: []byte(b), from: floods})
	}
	o.push(parcel{b: []byte("a"), from: modest})
	o.push(parcel{b: []byte("b"), from: modest})
	o.manage([]byte("M"), &net.UDPAddr{})
	if got := o.sent(time.Time{}); got != "M1a2b3" || o.queued != 0 {
		t.Errorf("it sends %q, and %d wait", got, o.queued)
	}
}

func TestOutboxDelays(t *testing.T) {
	o, from, began := newOutbox(), new(flow), time.Unix(1, 0)
	const many = "0123456789abcdefghijklmnopqrstuvwxyz"
	for i := range many { // at one time, in their order
		o.push(parcel{b: []byte(many[i : i+1]), from: from, due: began.Add(2)})
	}
	o.push(parcel{b: []byte("-"), from: from, due: began.Add(1)})
	for i, want := range []string{"", "-", many, ""} {
		if got := o.sent(began.Add(time.Duration(i))); got != want {
			t.Errorf("after %d it sends %q, want %q", i, got, want)
		}
	}
	if o.held != 0 || len(o.late) != 0 {
		t.Errorf("%d bytes are held", o.held)
	}
}

// One that floods leaves room for others, and nothing grows without end or waits.
func TestOutboxHasAnEnd(t *testing.T) {
	fill := func(o *outbox, d parcel) (n int) {
		for full := o.full; o.push(d); n++ {
			if o.full != full || n > 1<<20 {
				t.Fatal("it takes all, or counts what it takes")
			}
		}
		return n
	}
	o := newOutbox()
	if one, two := fill(o, parcel{from: new(flow)}), fill(o, parcel{from: new(flow)}); one != maxQueued/2 || two != maxQueued/4 {
		t.Errorf("there is room for %d and %d", one, two)
	}
	for range maxQueued + 3 {
		o.manage(nil, nil)
	}
	if o.full != 5 || len(o.first) != maxQueued {
		t.Errorf("%d had no room", o.full)
	}
	late := time.Unix(1, 0)
	if n := fill(newOutbox(), parcel{from: new(flow), due: late}); n != maxLate {
		t.Errorf("%d wait", n)
	}
	const big = 8000
	if n := fill(newOutbox(), parcel{from: new(flow), due: late, b: make([]byte, big)}); n != maxHeld/big {
		t.Errorf("%d big ones wait", n)
	}
}
