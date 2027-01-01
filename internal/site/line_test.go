// SPDX-License-Identifier: Apache-2.0

package site

import (
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
)

func fired(c <-chan time.Time) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestALineOfTime(t *testing.T) {
	epoch := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	base := clock.NewDriven(epoch.Add(3 * time.Second))
	l := NewLine(base)
	at := time.Date(2000, 5, 1, 0, 0, 0, 0, time.UTC) // before now, as a site may be
	if err := l.Set(epoch, at, 2); err != nil {
		t.Fatal(err)
	}
	if want := at.Add(6 * time.Second); !l.Now().Equal(want) || l.Scale() != 2 {
		t.Error(l.Now(), l.Scale())
	}
	first := l.After(10 * time.Second)
	base.Advance(4 * time.Second)
	if fired(first) {
		t.Error("early")
	}
	base.Advance(time.Second)
	if !fired(first) {
		t.Error("10 s of the site's are 5 at a scale of 2")
	}
	second := l.After(time.Hour)
	if err := l.Set(epoch, at.Add(2*time.Hour), 0); err != nil {
		t.Fatal(err)
	}
	if !fired(second) || !l.Now().Equal(at.Add(2*time.Hour)) {
		t.Error("a line that is ahead fires what it passes", l.Now())
	}
	base.Advance(time.Hour)
	if !l.Now().Equal(at.Add(2 * time.Hour)) {
		t.Error("at 0 the time stands", l.Now())
	}
	if l.Set(epoch, at, -1) == nil || !l.Now().Equal(at.Add(2*time.Hour)) || l.Scale() != 0 {
		t.Error("a scale out of range changes nothing")
	}
}
