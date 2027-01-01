// SPDX-License-Identifier: Apache-2.0

package site

import (
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
)

// Line is the time of a driven site, as its parent says it: site + scale x (now - epoch). It is a fabric.Clock, and until it
// is set it is the base clock.
type Line struct {
	base  clock.Clock
	speed *clock.Scaled

	mu     sync.Mutex
	behind time.Duration // by which the time is before that of speed, which only goes on
}

// NewLine is over the clock by which an epoch is.
func NewLine(base clock.Clock) *Line { return &Line{base: base, speed: clock.NewScaled(base)} }

// Now is the time of the site.
func (l *Line) Now() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.speed.Now().Add(-l.behind)
}

// After waits by the site's time. Where that goes back a wait ends early, so who waits for an instant looks at the time.
func (l *Line) After(d time.Duration) <-chan time.Time { return l.speed.After(d) }

// Scale is how fast the time goes.
func (l *Line) Scale() float64 { return l.speed.Scale() }

// Set has the time go by another line. The error is of a scale that no clock can have.
func (l *Line) Set(epoch, site time.Time, scale float64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.speed.SetScale(scale); err != nil {
		return fabric.ErrQuality
	}
	at := site.Add(time.Duration(float64(l.base.Now().Sub(epoch)) * scale))
	now := l.speed.Now()
	ahead := at.Sub(now.Add(-l.behind))
	// Advance fires the waits that the line passes, and moves at most to the year 9999.
	if ahead <= 0 || l.speed.Advance(ahead) != nil {
		l.behind = now.Sub(at)
	} else if scale != 0 {
		l.behind = l.speed.Now().Sub(at)
	}
	return nil
}
