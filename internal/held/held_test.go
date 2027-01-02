// SPDX-License-Identifier: Apache-2.0

package held

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/process/caught"
)

func TestAPanicEndsItsGroupAndThoseAround(t *testing.T) {
	outer, _ := New(t.Context())
	inner, ctx := New(outer.ctx)
	other, _ := New(outer.ctx)
	beside, _ := New(t.Context())
	inner.Go(func() { <-ctx.Done() })
	inner.Go(func() { panic("what it was") })
	inner.Wait()
	for name, g := range map[string]*Group{"its own": inner, "the one around": outer, "one in that": other} {
		if err := g.Err(); !errors.Is(err, ErrPanic) || err.Error() != "a panic: what it was" {
			t.Errorf("%s has %v", name, err)
		}
	}
	if p, ok := errors.AsType[*Panic](inner.Err()); !ok || !strings.Contains(string(p.Stack), "held_test.go") {
		t.Error("nothing says where it was")
	}
	if beside.Err() != nil || beside.ctx.Err() != nil {
		t.Error("another group ends too")
	}
}

func TestAnEndIsNoPanic(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g, _ := New(ctx)
	cancel()
	if <-g.ctx.Done(); g.Err() != nil {
		t.Error(g.Err())
	}
	if g, _ = New(t.Context()); g.Err() != nil {
		t.Error(g.Err())
	}
	if g.End(); g.Err() != nil || g.ctx.Err() == nil {
		t.Error(g.Err(), g.ctx.Err())
	}
}

func TestWhatOthersCallIsHeldToo(t *testing.T) {
	g, ctx := New(t.Context())
	g.Do(func() { panic("called") })
	if <-ctx.Done(); !errors.Is(g.Err(), ErrPanic) {
		t.Error(g.Err())
	}
	ended, end := context.WithCancel(t.Context())
	late, ctx := New(t.Context())
	late.After(ended, func() { panic("late") })
	end()
	if <-ctx.Done(); !errors.Is(late.Err(), ErrPanic) {
		t.Error(late.Err())
	}
	if err := Call(func() error { return io.EOF }); err != io.EOF {
		t.Error(err)
	}
}

// A panic that is held is told to whoever asked for panics, once, and is the error that it was before.
func TestAHeldPanicIsTold(t *testing.T) {
	var told []caught.Caught
	caught.Tell(func(c caught.Caught) { told = append(told, c) })
	defer caught.Tell(nil)
	if err := Call(func() error { return io.EOF }); err != io.EOF || len(told) != 0 {
		t.Fatal(err, told)
	}
	err := Call(func() error { panic("what it was") })
	if !errors.Is(err, ErrPanic) || err.Error() != "a panic: what it was" {
		t.Error(err)
	}
	if len(told) != 1 || len(told[0].Frames) == 0 || told[0].Frames[0].File != "held_test.go" {
		t.Errorf("told %+v", told)
	}
}
