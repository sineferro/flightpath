// SPDX-License-Identifier: Apache-2.0

package fabric

import (
	"math"
	"reflect"
	"slices"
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

// Who sets it all says which cables are in, and whether they are up comes of that and of the power.
func TestCablesSetWhatIsIn(t *testing.T) {
	c := twoCables(t)
	links := c.Save().Links
	links[0].Up = false
	s, _ := c.State()
	all := s.Enclosures
	all["other"] = Enclosure{}
	if err := c.Set(links, all); err != nil {
		t.Fatal(err)
	}
	has := c.Save()
	if s, _ = c.State(); has.Links[0].Up || !has.Links[1].Up || s.Links[0].Up || s.Links[1].Up {
		t.Errorf("%+v, and as a state %+v", has.Links, s.Links)
	}
	all["other"] = Enclosure{Powered: true}
	if err := c.Set(links, all); err != nil {
		t.Fatal(err)
	}
	if s, _ = c.State(); s.Links[0].Up || !s.Links[1].Up {
		t.Errorf("with power it is %+v", s.Links)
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
	part := c.Part(Portion{Cable: func(l Link) bool { return l.A == hostPort }, Port: func(End) bool { return false },
		Follows: true})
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

// Two parts are two networks: a plug that is moved to a port of the other is gone from its own, and a stray in the other.
func TestAPlugInAnotherPart(t *testing.T) {
	c := twoCables(t)
	of := func(a, switchPort End) (Source, func(End) bool) {
		has := func(e End) bool { return e.Enclosure == switchPort.Enclosure }
		return c.Part(Portion{Cable: func(l Link) bool { return l.A == a }, Port: has, Follows: true}), has
	}
	first, _ := of(hostPort, leafPort)
	if err := c.Move(hostPort, freePort); err != nil {
		t.Fatal(err)
	}
	if is, _ := first.State(); is.Links[0].To != freePort {
		t.Fatalf("before there is another part it is %+v", is)
	}
	second, _ := of(otherPort, farPort) // it is made with the plug already there
	gone, changedFirst := first.State()
	there, changedSecond := second.State()
	if want := (Link{A: hostPort, B: leafPort}); gone.Links[0] != want || len(gone.Strays) != 0 || len(gone.Enclosures) != 2 {
		t.Errorf("its own has %+v", gone)
	}
	if want := []Link{{A: hostPort, B: leafPort, To: freePort}}; !slices.Equal(there.Strays, want) ||
		len(there.Links) != 1 {
		t.Errorf("the other has %+v", there)
	}
	whole, _ := c.State()
	if l := whole.Links[0]; l.Up || l.To != freePort || !c.Misplaced(l) || !c.Save().Links[0].Up {
		t.Errorf("among all cables it is %+v", l)
	}
	if err := c.Set(c.Save().Links, whole.Enclosures); err != nil || !c.Save().Links[0].Up {
		t.Errorf("a cable that is in and misplaced is out once it is set, %v", err)
	}
	if err := c.Move(hostPort, leafPort); err != nil {
		t.Fatal(err)
	}
	<-changedFirst
	<-changedSecond
	back, _ := first.State()
	left, _ := second.State()
	if !back.Links[0].Up || len(left.Strays) != 0 {
		t.Errorf("moved back it is %+v and %+v", back, left)
	}
}

// A part that does not follow a plug has the cable down in any other port, and so has the whole.
func TestAPlugThatIsNotFollowed(t *testing.T) {
	for _, follows := range []bool{false, true} {
		c := twoCables(t)
		part := c.Part(Portion{Cable: func(l Link) bool { return l.A == hostPort }, Port: func(End) bool { return true },
			Follows: follows})
		if err := c.Move(hostPort, freePort); err != nil {
			t.Fatal(err)
		}
		if err := c.Power("far", true); err != nil {
			t.Fatal(err)
		}
		own, _ := part.State()
		all, _ := c.State()
		if own.Links[0] != all.Links[0] || own.Links[0].To != freePort || own.Links[0].Up != follows {
			t.Errorf("followed %t, it is %+v and among all %+v", follows, own.Links[0], all.Links[0])
		}
	}
}

// A part that follows plugs may have some cables whose plugs it does not: such a cable is down while its plug is moved.
func TestACableThatStays(t *testing.T) {
	c := twoCables(t)
	part := c.Part(Portion{Cable: func(Link) bool { return true }, Port: func(End) bool { return true }, Follows: true,
		Stays: func(l Link) bool { return l.A == hostPort }})
	for _, to := range []End{freePort, leafPort} {
		if err := c.Move(hostPort, to); err != nil {
			t.Fatal(err)
		}
		whole, _ := c.State()
		is, _ := part.State()
		moved := to != leafPort
		if l := whole.Links[0]; l.Up == moved || c.Misplaced(l) != moved || is.Links[0].Up == moved {
			t.Errorf("with the plug in %v it is %+v, and of the part %+v", to, l, is.Links[0])
		}
	}
}
