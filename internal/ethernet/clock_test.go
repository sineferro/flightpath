// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// siteClock goes on by the test alone.
type siteClock struct {
	now   time.Time
	asked chan time.Duration
	due   chan time.Time
}

func (c *siteClock) Now() time.Time { return c.now }
func (c *siteClock) After(d time.Duration) <-chan time.Time {
	c.asked <- d
	return c.due
}

// LLDP goes by the site's clock, and what guards this computer by its own.
func TestTheSiteHasATimeOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, "host-1/eth0 leaf-1/swp1", "host-2/eth0 leaf-1/swp2")
		c := &siteClock{now: time.Unix(1e9, 0), asked: make(chan time.Duration, 100), due: make(chan time.Time)}
		l.f.Clock = c
		l.serve()
		card := l.cards["host-2/eth0"]
		for len(card.out) > 0 {
			<-card.out
		}
		time.Sleep(100 * time.Second)
		synctest.Wait()
		if len(card.out) > 0 || l.f.seconds.Load() != 0 {
			t.Error("the site stands, and a switch speaks")
		}
		frame := slices.Concat([]byte("\xff\xff\xff\xff\xff\xff\x52\x54\x00\x00\x00\x01\x88\xb5"), make([]byte, 50))
		flood := func() int {
			for range maxFlooded + 10 {
				l.cards["host-1/eth0"].in <- frame
			}
			synctest.Wait()
			got := len(card.out)
			for len(card.out) > 0 {
				<-card.out
			}
			return got
		}
		if first := flood(); first == 0 {
			t.Error("nothing gets through")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if second := flood(); second == 0 {
			t.Error("a limit that is of this computer waits for the site")
		}
		// The clock is late by a while, and what is due is made good.
		if d := <-c.asked; d != time.Second {
			t.Error("the first second takes", d)
		}
		c.now = c.now.Add(1300 * time.Millisecond)
		c.due <- c.now
		synctest.Wait()
		if d := <-c.asked; d != 700*time.Millisecond {
			t.Error("the next second takes", d)
		}
		if len(card.out) != 1 {
			t.Errorf("a second of the site has %d frames of LLDP", len(card.out))
		}
		// A parent may set the time far from where it was, and no second of what was passed over is made good.
		for _, jump := range []time.Duration{time.Hour, -2 * time.Hour} {
			c.now = c.now.Add(jump)
			c.due <- c.now
			synctest.Wait()
			if d := <-c.asked; d != time.Second {
				t.Error("after a jump of", jump, "the next second takes", d)
			}
		}
		l.stop()
	})
}

func TestAPortThatIsMissingIsTriedAgainWhileTheSiteStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, twoSpines[1:]...)
		l.f.Clock = &siteClock{now: time.Unix(1e9, 0), asked: make(chan time.Duration, 100), due: make(chan time.Time)}
		l.serve()
		defer l.stop()
		l.missing(a, true)
		l.site(twoSpines...)
		l.trouble("without a port", "host-a/eth0: unexpected EOF")
		l.missing(a, false)
		pass(retryEvery * time.Second)
		if l.trouble("once it is there", ""); !l.open(a) {
			t.Error("the port is not open")
		}
	})
}

// It is after what the site has at the call, also where Serve was not told of that yet.
func TestSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, "host-1/eth0 leaf-1/swp1", "host-2/eth0 leaf-1/swp2")
		l.serve()
		l.src.mu.Lock()
		l.src.state.Links = cabled("host-1/eth0 leaf-1/swp1 out", "host-2/eth0 leaf-1/swp2")
		l.src.mu.Unlock()
		if err := l.f.Settle(t.Context()); err != nil {
			t.Fatal(err)
		}
		if l.f.now.Load().lines[end("host-1/eth0")] != nil {
			t.Error("the cable is out, and frames pass")
		}
		l.stop()
	})
}
