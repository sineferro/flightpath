// SPDX-License-Identifier: Apache-2.0

// Package held runs the goroutines of a network, so that a panic in one of them ends that network and not the program.
package held

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/sineferro/libhootl/process/caught"
)

// ErrPanic is that a part of the code failed in a way that nobody foresaw.
var ErrPanic = errors.New("a panic")

// Panic is what a goroutine ended with.
type Panic struct {
	Value any
	Stack []byte
}

func (p *Panic) Error() string { return fmt.Sprintf("%v: %v", ErrPanic, p.Value) }
func (p *Panic) Unwrap() error { return ErrPanic }

// Call does f, and has a panic in it as an error.
func Call(f func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			caught.Panic(v)
			err = &Panic{v, debug.Stack()}
		}
	}()
	return f()
}

type key struct{}

// Group is goroutines that end together. The first panic in one of them ends the group's context, and that of the group that this
// one was made in.
type Group struct {
	all    sync.WaitGroup
	ctx    context.Context
	cancel context.CancelCauseFunc
	within *Group
}

// New gives a group and its context, which ends with ctx, with a panic, and by End.
func New(ctx context.Context) (*Group, context.Context) {
	g := new(Group)
	g.within, _ = ctx.Value(key{}).(*Group)
	g.ctx, g.cancel = context.WithCancelCause(ctx)
	g.ctx = context.WithValue(g.ctx, key{}, g)
	return g, g.ctx
}

// Do does f here, for who calls from a goroutine that is not the group's.
func (g *Group) Do(f func()) {
	if err := Call(func() error { f(); return nil }); err != nil {
		g.Fail(err)
	}
}

// Fail is for a panic that was held by other means.
func (g *Group) Fail(err error) {
	for ; g != nil; g = g.within {
		g.cancel(err)
	}
}

// Go does f in a goroutine.
func (g *Group) Go(f func()) { g.all.Go(func() { g.Do(f) }) }

// After does f once ctx has ended, unless the function that it gives is called before.
func (g *Group) After(ctx context.Context, f func()) (stop func() bool) {
	return context.AfterFunc(ctx, func() { g.Do(f) })
}

// End ends the group's context.
func (g *Group) End() { g.cancel(nil) }

// Wait is until every goroutine has ended.
func (g *Group) Wait() { g.all.Wait() }

// Err is the first panic, or nil.
func (g *Group) Err() error {
	if err := context.Cause(g.ctx); errors.Is(err, ErrPanic) {
		return err
	}
	return nil
}
