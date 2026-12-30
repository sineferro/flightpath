// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

var (
	crash = fabric.Fault{Kind: fabric.ManagerCrash}
	hang  = fabric.Fault{Kind: fabric.ManagerHang}
	lost  = fabric.Fault{Kind: fabric.PartitionLost, Of: "0x0007"}
)

// faulty is a trial whose faults and trouble are told to the test.
func faulty(t *testing.T, cables []string, dark ...string) (tr *trial, faults chan []fabric.Fault, trouble chan error) {
	faults, trouble = make(chan []fabric.Fault, 100), make(chan error, 100)
	tr = standIns(t)
	tr.with = func(f *Fabric) {
		f.Faulty = func(all []fabric.Fault) { faults <- all }
		f.Trouble = func(err error) { trouble <- err }
	}
	return tr.serve(cables, dark...), faults, trouble
}

func (tr *trial) does(do func(*Fabric) error, want error) {
	tr.Helper()
	if err := do(tr.f); !errors.Is(err, want) {
		tr.Fatalf("%v, want %v", err, want)
	}
}

func (tr *trial) fails(f fabric.Fault, want error) {
	tr.Helper()
	tr.does(func(x *Fabric) error { return x.Fail(standin.Context(tr), f) }, want)
}

func (tr *trial) mends(f fabric.Fault) {
	tr.Helper()
	tr.does(func(x *Fabric) error { return x.Mend(standin.Context(tr), f) }, nil)
}

func told(t *testing.T, faults chan []fabric.Fault, want ...fabric.Fault) {
	t.Helper()
	if got := await.Within(t, faults, "a word of the faults"); !reflect.DeepEqual(got, want) {
		t.Fatalf("the faults are %v, want %v", got, want)
	}
}

func TestACrashOfTheManagerLastsUntilItIsMended(t *testing.T) {
	tr, faults, trouble := faulty(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	tr.fails(crash, nil)
	tr.told("X 4")
	sm.gone(t)
	told(t, faults, crash)
	tr.managed(ErrManager)
	tr.fails(crash, nil)
	tr.fails(hang, fabric.ErrNoManager)
	tr.src.set([]string{triedCables[0], triedCables[1] + " down", triedCables[2]})
	tr.told(`Unlink "b/hca0"[1]`)
	if len(tr.stands) > 0 || len(faults) > 0 || len(trouble) > 0 {
		t.Error("it was started, or told of what is no news")
	}
	tr.mends(crash)
	told(t, faults)
	tr.opensm().say("SUBNET UP\n")
	tr.managed(nil)
	tr.mends(crash)
	if len(faults) > 0 || len(trouble) > 0 {
		t.Error("it was told of what is no news")
	}
}

func TestTroubleOfTheManagerIsNoFault(t *testing.T) {
	tr, faults, trouble := faulty(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	tr.kill(sm)
	tr.told("X 4")
	tr.pauses()
	if err := await.Within(t, trouble, "the trouble"); !strings.Contains(err.Error(), "ended by itself") {
		t.Error(err)
	}
	tr.fails(crash, nil) // while it is waited with
	told(t, faults, crash)
	if err := await.Within(t, trouble, "the end of the trouble"); err != nil {
		t.Error(err)
	}
	tr.mends(crash)
	sm = tr.opensm()
	sm.say("SUBNET UP\n")
	tr.managed(nil)
	tr.kill(sm)
	tr.told("X 4")
	tr.pauses()
	if err := await.Within(t, trouble, "the trouble"); err == nil {
		t.Error("it is told of none")
	}
	tr.again <- time.Time{}
	tr.opensm().say("SUBNET UP\n")
	if err := await.Within(t, trouble, "the end of the trouble"); err != nil {
		t.Error(err)
	}
}

func TestNoPowerIsNoNewsOfTrouble(t *testing.T) {
	tr, _, trouble := faulty(t, triedCables, "a")
	tr.isUp()
	for range 3 { // each a turn of Serve, or more
		tr.does(func(f *Fabric) error { return f.Settle(standin.Context(t)) }, nil)
	}
	if len(trouble) > 0 {
		t.Errorf("it is told %d times that there is none", len(trouble))
	}
}

func TestNoPowerMendsTheManager(t *testing.T) {
	tr, faults, _ := faulty(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	for _, f := range []fabric.Fault{crash, hang} {
		tr.fails(f, nil)
		told(t, faults, f)
		if f == crash {
			tr.told("X 4")
		}
		tr.src.set(triedCables, "a")
		told(t, faults)
		if f == hang {
			tr.told("X 4")
		}
		tr.fails(f, fabric.ErrNoManager)
		tr.src.set(triedCables)
		tr.opensm().say("SUBNET UP\n")
		tr.managed(nil)
	}
}

// stopped waits until a process stands, or runs.
func stopped(t *testing.T, pid int, want bool) {
	t.Helper()
	for end := time.Now().Add(standin.Limit); ; time.Sleep(time.Millisecond) {
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil || time.Now().After(end) {
			t.Fatalf("the process does not come to be stopped %t: %s, %v", want, b, err)
		}
		if _, state, _ := strings.Cut(string(b), ") "); (state[0] == 'T') == want {
			return
		}
	}
}

func TestAManagerThatHangs(t *testing.T) {
	tr, faults, _ := faulty(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	tr.fails(hang, nil)
	tr.fails(hang, nil)
	told(t, faults, hang)
	stopped(t, sm.pid, true)
	tr.managed(nil) // nobody has noticed
	tr.src.set([]string{triedCables[0], triedCables[1] + " down", triedCables[2]})
	tr.told(`Unlink "b/hca0"[1]`)
	tr.mends(hang)
	told(t, faults)
	stopped(t, sm.pid, false)
	sm.looks(t) // at the link that went meanwhile
	tr.fails(hang, nil)
	told(t, faults, hang)
	tr.fails(crash, nil)
	told(t, faults, crash)
	sm.gone(t)
}

// To give P_Keys new places another OpenSM is started, and that one would not hang.
func TestAHangLastsWherePlacesAreUsedUp(t *testing.T) {
	tr, _, _ := faulty(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	tr.fails(hang, nil)
	stopped(t, sm.pid, true)
	seen := func() {
		for range 2 { // the first may be answered before the change is seen
			if _, err := tr.f.Ports(standin.Context(t)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for key := range partition.PKey(cardKeys + 1) {
		member := partition.Member{GUID: portOf("b/hca0")}
		if err := tr.parts.Add(t.Context(), partition.Keyed{Key: key + 1, Members: []partition.Member{member}}); err != nil {
			t.Fatal(err)
		}
		seen()
		if err := tr.parts.Remove(t.Context(), key+1, []partition.GUID{member.GUID}); err != nil {
			t.Fatal(err)
		}
		seen()
	}
	stopped(t, sm.pid, true)
	tr.mends(hang)
	sm.gone(t)
	tr.told("X 4")
	tr.opensm()
	tr.keeps("FALSE")
}

func TestALostPartition(t *testing.T) {
	tr, faults, _ := faulty(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	p := partition.Keyed{Key: 7, Members: []partition.Member{{GUID: portOf("b/hca0")}}}
	is := func(of ...partition.Keyed) {
		t.Helper()
		if got, want := sm.looks(t), fmt.Sprintf("%q", partitionsFile(of)); got != want {
			t.Fatalf("OpenSM has\n%s\nwant\n%s", got, want)
		}
	}
	tr.fails(lost, fabric.ErrNoPartition)
	tr.fails(fabric.Fault{Kind: fabric.PartitionLost, Of: "seven"}, fabric.ErrNoPartition)
	tr.fails(fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf"}, fabric.ErrKind)
	if err := tr.parts.Add(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	is(p)
	tr.fails(lost, nil)
	told(t, faults, lost)
	is()
	if all, _ := tr.parts.All(); len(all) != 1 {
		t.Error("who manages the partitions sees it: ", all)
	}
	tr.mends(lost)
	told(t, faults)
	is(p)
	tr.fails(lost, nil)
	told(t, faults, lost)
	is()
	if err := tr.parts.Remove(t.Context(), 7, []partition.GUID{p.Members[0].GUID}); err != nil {
		t.Fatal(err)
	}
	told(t, faults)
}

// panics is a log that does so at a text, as any code may that is called from a goroutine of the fabric's.
type panics struct {
	slog.Handler
	at string
}

func (p panics) Enabled(context.Context, slog.Level) bool { return true }

func (p panics) Handle(ctx context.Context, r slog.Record) error {
	if strings.Contains(r.Message, p.at) {
		panic(p.at)
	}
	return p.Handler.Handle(ctx, r)
}

// The goroutine that takes what cards send has the hub's lock then, and leave needs it.
func TestAPanicOfTheHubIsHeld(t *testing.T) {
	l := newLab(t, nil)
	l.leave()
	group, ctx := held.New(t.Context())
	h, leave, err := l.fabric.join(ctx, slog.New(panics{slog.DiscardHandler, "a card is refused"}))
	if err != nil {
		t.Fatal(err)
	}
	newCard(t, 0x1234, h.conn.LocalAddr().String()).connect()
	await.Within(t, ctx.Done(), "the end of all")
	left := make(chan struct{})
	go func() { leave(); close(left) }()
	await.Within(t, left, "the end of the hub")
	if err := group.Err(); !errors.Is(err, held.ErrPanic) {
		t.Error(err)
	}
}

// Two fabrics are two of ibsim's, whose names are of the network namespace. Two processes there may have one number, each in a
// container of its own.
func TestFabricsAreApart(t *testing.T) {
	first, _, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	one, other := first.Environment()["IBSIM_SOCKNAME"], second.Environment()["IBSIM_SOCKNAME"]
	form := regexp.MustCompile(fmt.Sprintf(`^flightpath-%d-[A-Z2-7]{8}$`, os.Getpid()))
	if one == other || !form.MatchString(one) || !form.MatchString(other) {
		t.Errorf("they are at %s and %s", one, other)
	}
}

// Once it has settled, ibsim was told already, however the change and the turns of Serve fall.
func TestSettle(t *testing.T) {
	t.Parallel()
	tr := serve(t, triedCables)
	tr.opensm().say("SUBNET UP\n")
	tr.isUp()
	out := []string{triedCables[0], triedCables[1] + " down", triedCables[2]}
	ctx, cancel := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { // others ask too, so that changes fall at any point of a turn
		defer close(over)
		for tr.f.Settle(ctx) == nil {
		}
	}()
	defer func() { cancel(); <-over }()
	for i := range 2000 {
		tr.src.set([][]string{out, triedCables}[i%2])
		tr.does(func(f *Fabric) error { return f.Settle(standin.Context(t)) }, nil)
		select {
		case <-tr.commands:
		default:
			t.Fatal("it has settled, and ibsim has not the change", i)
		}
	}
	cancel()
	tr.does(func(f *Fabric) error { return f.Settle(ctx) }, context.Canceled)
}
