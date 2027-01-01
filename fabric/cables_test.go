// SPDX-License-Identifier: Apache-2.0

package fabric

import (
	"maps"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"
)

var (
	hostPort, leafPort  = End{"host", "eth0"}, End{"leaf", "p1"}
	otherPort, farPort  = End{"other", "eth0"}, End{"far", "p1"}
	freePort, spareHost = End{"far", "p2"}, End{"host", "eth1"}
)

func twoCables(t *testing.T) *Cables {
	t.Helper()
	c, err := NewCables([]Link{{A: hostPort, B: leafPort, Up: true}, {A: otherPort, B: farPort, Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCables(t *testing.T) {
	c := twoCables(t)
	first := Link{A: hostPort, B: leafPort, Up: true}
	with := func(f func(*Link)) Link { l := first; f(&l); return l }
	moved := func(up bool) Link { return with(func(l *Link) { l.To, l.Up = freePort, up }) }
	for _, step := range []struct {
		name string
		act  func() error
		want Link
	}{
		{"out", func() error { return c.Plug(hostPort, false) }, with(func(l *Link) { l.Up = false })},
		{"no power while it is out", func() error { return c.Power("leaf", false) }, with(func(l *Link) { l.Up = false })},
		{"in without power", func() error { return c.Plug(leafPort, true) }, with(func(l *Link) { l.Up = false })},
		{"power", func() error { return c.Power("leaf", true) }, first},
		{"lossy", func() error { return c.Impair(leafPort, 0.5, time.Second) },
			with(func(l *Link) { l.Loss, l.Delay = 0.5, time.Second })},
		{"whole", func() error { return c.Impair(leafPort, 0, 0) }, first},
		{"moved", func() error { return c.Move(hostPort, freePort) }, moved(true)},
		{"no power where it is", func() error { return c.Power("far", false) }, moved(false)},
		{"power where it is", func() error { return c.Power("far", true) }, moved(true)},
		{"no power where it was", func() error { return c.Power("leaf", false) }, moved(true)},
		{"power where it was", func() error { return c.Power("leaf", true) }, moved(true)},
		{"back", func() error { return c.Move(hostPort, leafPort) }, first},
	} {
		before, changed := c.State()
		was := before.Links[0]
		if err := step.act(); err != nil {
			t.Fatal(step.name, err)
		}
		select {
		case <-changed:
		default:
			t.Error(step.name, "tells nobody")
		}
		now, changed := c.State()
		if now.Links[0] != step.want {
			t.Errorf("%s: %+v, want %+v", step.name, now.Links[0], step.want)
		}
		if before.Links[0] != was {
			t.Error(step.name, "changes a state that was given")
		}
		if err := step.act(); err != nil {
			t.Error(step.name, "again:", err)
		}
		select {
		case <-changed:
			t.Error(step.name, "again tells of a change")
		default:
		}
	}
	s, _ := c.State()
	if want := map[string]Enclosure{"host": {Powered: true}, "other": {Powered: true}, "far": {true, Run{Life: 1}},
		"leaf": {true, Run{Life: 2}}}; !reflect.DeepEqual(s.Enclosures, want) {
		t.Errorf("the enclosures are %+v, want %+v", s.Enclosures, want)
	}
}

func TestCablesRefuse(t *testing.T) {
	c := twoCables(t)
	if err := c.Plug(otherPort, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Move(hostPort, farPort); err != nil {
		t.Fatal("the port of a cable that is out is free, and it says", err)
	}
	before, changed := c.State()
	for name, step := range map[string]struct {
		got, want error
	}{
		"in where another is": {c.Plug(otherPort, true), ErrTaken},
		"both ends in one":    {c.Move(hostPort, hostPort), ErrTaken},
		"no cable":            {c.Plug(freePort, false), ErrNoCable},
		"to nowhere":          {c.Move(hostPort, End{"none", "p1"}), ErrNoEnclosure},
		"no enclosure":        {c.Power("none", false), ErrNoEnclosure},
		"more than all lost":  {c.Impair(hostPort, 1.1, 0), ErrQuality},
		"less than none":      {c.Impair(hostPort, -0.1, 0), ErrQuality},
		"no number":           {c.Impair(hostPort, math.NaN(), 0), ErrQuality},
		"before it is sent":   {c.Impair(hostPort, 0, -1), ErrQuality},
	} {
		if step.got != step.want {
			t.Errorf("%s: %v, want %v", name, step.got, step.want)
		}
	}
	select {
	case <-changed:
		t.Error("a refusal tells of a change")
	default:
	}
	if now, _ := c.State(); !reflect.DeepEqual(now, before) {
		t.Errorf("it is %+v, and was %+v", now, before)
	}
	if _, err := NewCables([]Link{{A: hostPort, B: leafPort}, {A: spareHost, B: leafPort}}); err != ErrTaken {
		t.Error("two cables are meant for one port:", err)
	}
}

func TestCablesTakeThePortOfOneThatIsOut(t *testing.T) {
	given := []Link{{A: hostPort, B: leafPort}, {A: otherPort, B: farPort, Up: true}}
	c, err := NewCables(given)
	if err != nil {
		t.Fatal(err)
	}
	given[0].Up = true // is of no matter any more
	if err := c.Move(otherPort, leafPort); err != nil {
		t.Error(err)
	}
	if s, _ := c.State(); s.Links[0].Up || !s.Links[1].Up {
		t.Errorf("%+v", s.Links)
	}
}

// A state says of a cable without power that it is not up, and only its name says whether it is pulled too.
func TestCablesSetWhatIsPulled(t *testing.T) {
	c := twoCables(t)
	s, _ := c.State()
	for i := range s.Links {
		s.Links[i].Up = false
	}
	s.Enclosures = maps.Clone(s.Enclosures)
	s.Enclosures["leaf"] = Enclosure{}
	s.Enclosures["other"] = Enclosure{}
	if err := c.Set(s, s.Links[0].B); err != nil {
		t.Fatal(err)
	}
	if has := c.Save(); has.Links[0].Up || !has.Links[1].Up {
		t.Errorf("%+v", has.Links)
	}
}

func TestCablesByMany(t *testing.T) {
	c := twoCables(t)
	var all sync.WaitGroup
	for _, at := range []End{hostPort, otherPort} {
		all.Go(func() {
			for i := range 101 {
				if err := c.Plug(at, i%2 == 1); err != nil {
					t.Error(err)
				}
			}
		})
	}
	all.Wait()
	if s, _ := c.State(); s.Links[0].Up || s.Links[1].Up {
		t.Errorf("an act is lost: %+v", s.Links)
	}
}

func TestCablesSaveAndRestore(t *testing.T) {
	c := twoCables(t)
	for _, err := range []error{c.Plug(hostPort, false), c.Power("leaf", false), c.Power("other", false),
		c.Move(otherPort, freePort), c.Impair(otherPort, 0.5, time.Second)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := Saved{Links: []Link{{A: hostPort, B: leafPort},
		{A: otherPort, B: farPort, To: freePort, Up: true, Loss: 0.5, Delay: time.Second}}, // in, and at an end without power
		Power: map[string]bool{"host": true, "leaf": false, "other": false, "far": true}}
	saved := c.Save()
	if !reflect.DeepEqual(saved, want) {
		t.Fatalf("saved is %+v, want %+v", saved, want)
	}
	was, _ := c.State()
	for name, to := range map[string]*Cables{"the same": c, "another": twoCables(t)} {
		if err := to.Power("leaf", true); err != nil {
			t.Fatal(err)
		}
		if err := to.Power("host", false); err != nil {
			t.Fatal(err)
		}
		before, changed := to.State()
		if err := to.Restore(saved); err != nil {
			t.Fatal(name, err)
		}
		<-changed
		now, still := to.State()
		if !reflect.DeepEqual(now.Links, was.Links) || !reflect.DeepEqual(to.Save(), saved) {
			t.Errorf("%s: %+v, want %+v", name, now, was)
		}
		if now.Enclosures["host"].Run.Life != before.Enclosures["host"].Run.Life+1 ||
			now.Enclosures["far"] != before.Enclosures["far"] {
			t.Errorf("%s: the runs are %+v, and were %+v", name, now.Enclosures, before.Enclosures)
		}
		if err := to.Restore(saved); err != nil {
			t.Error(err)
		}
		select {
		case <-still:
			t.Error(name, "tells of a restore that changes nothing")
		default:
		}
	}
	first := func(f func(*Link)) Saved {
		h := c.Save()
		f(&h.Links[0])
		return h
	}
	fewer, others := c.Save(), c.Save()
	delete(fewer.Power, "far")
	delete(others.Power, "far")
	others.Power["near"] = true
	for name, r := range map[string]struct {
		has  Saved
		want error
	}{
		"a cable less":      {Saved{saved.Links[:1], saved.Power}, ErrOther},
		"another cable":     {first(func(l *Link) { l.B = spareHost }), ErrOther},
		"an enclosure less": {fewer, ErrOther},
		"another enclosure": {others, ErrOther},
		"two in one port":   {first(func(l *Link) { l.Up, l.To = true, freePort }), ErrTaken},
		"no such loss":      {first(func(l *Link) { l.Loss = 2 }), ErrQuality},
	} {
		if err := c.Restore(r.has); err != r.want || !reflect.DeepEqual(c.Save(), saved) {
			t.Errorf("%s: %v, want %v, and it is %+v", name, err, r.want, c.Save())
		}
	}
}

// A part shows its own cables and what they are at, and is another state only when one of these is.
func TestAPartOfCables(t *testing.T) {
	c := twoCables(t)
	part := c.Part(func(l Link) bool { return l.A == hostPort })
	want := State{Links: []Link{{A: hostPort, B: leafPort, Up: true}},
		Enclosures: map[string]Enclosure{"host": {Powered: true}, "leaf": {Powered: true}}}
	is, changed := part.State()
	if !reflect.DeepEqual(is, want) {
		t.Fatalf("%+v", is)
	}
	for _, other := range []func() error{
		func() error { return c.Plug(otherPort, false) }, func() error { return c.Power("far", false) },
		func() error { return c.Power("other", false) },
	} {
		if err := other(); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-changed:
		t.Fatal("what is of another part tells this one")
	default:
	}
	if err := c.Move(hostPort, freePort); err != nil { // its plug is now at an enclosure that is not its own
		t.Fatal(err)
	}
	<-changed
	want.Links[0].To, want.Links[0].Up = freePort, false
	want.Enclosures["far"] = Enclosure{}
	if is, _ := part.State(); !reflect.DeepEqual(is, want) {
		t.Errorf("%+v", is)
	}
}
