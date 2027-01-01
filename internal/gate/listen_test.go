// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

type power struct {
	mu      sync.Mutex
	on      bool
	changed chan struct{}
}

func (p *power) State() (fabric.State, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return fabric.State{Enclosures: map[string]fabric.Enclosure{"sw": {Powered: p.on}, "other": {Powered: !p.on}}}, p.changed
}

func (p *power) set(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.on = on
	close(p.changed)
	p.changed = make(chan struct{})
}

func freeAddress(t *testing.T) string {
	l, err := net.Listen("tcp", isolate.Loopback())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func TestTheServiceFollowsThePower(t *testing.T) {
	src := &power{changed: make(chan struct{})}
	address := freeAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	began, up, down, over := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		over <- follow(ctx, src, "sw", address, func() { close(began) }, func(ctx context.Context, l net.Listener) error {
			up <- struct{}{}
			<-ctx.Done()
			l.Close()
			down <- struct{}{}
			return nil
		})
	}()
	await.Within(t, began, "its beginning")
	for range 2 {
		if c, err := net.Dial("tcp", address); err == nil {
			c.Close()
			t.Fatal("it listens without power")
		}
		src.set(true)
		await.Within(t, up, "the service")
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		src.set(false)
		await.Within(t, down, "the end of the service")
	}
	src.set(true)
	await.Within(t, up, "the service")
	src.set(true)
	cancel()
	await.Within(t, down, "the end of the service")
	if err := await.Within(t, over, "its end"); err != nil {
		t.Fatal(err)
	}
}

func TestTheServiceBeginsBeforeReady(t *testing.T) {
	src := &power{on: true, changed: make(chan struct{})}
	address := freeAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	var dialed error
	err := follow(ctx, src, "sw", address, func() {
		var c net.Conn
		if c, dialed = net.Dial("tcp", address); dialed == nil {
			c.Close()
		}
		cancel()
	}, func(ctx context.Context, l net.Listener) error { <-ctx.Done(); return l.Close() })
	if err != nil || dialed != nil {
		t.Fatal(err, dialed)
	}
}

func TestTheServiceEndsWithAnError(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	src := &power{on: true, changed: make(chan struct{})}
	if err := follow(context.Background(), src, "sw", taken.Addr().String(), func() {}, nil); err == nil {
		t.Error("the address is taken, and it served")
	}
	err = follow(context.Background(), src, "sw", freeAddress(t), func() {}, func(_ context.Context, l net.Listener) error {
		l.Close()
		return io.ErrUnexpectedEOF
	})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("the service failed, and it gave %v", err)
	}
	over := make(chan error, 1)
	go func() {
		over <- follow(context.Background(), src, "sw", freeAddress(t), func() {}, func(_ context.Context, l net.Listener) error {
			l.Close()
			panic("a service")
		})
	}()
	if err := await.Within(t, over, "its end"); !errors.Is(err, held.ErrPanic) {
		t.Errorf("the service failed badly, and it gave %v", err)
	}
}

func TestCheckAddress(t *testing.T) {
	for _, c := range []struct {
		address     string
		plain, with error
	}{
		{"127.0.0.1:80", nil, nil},
		{"[::1]:0", nil, nil},
		{"0.0.0.0:0", ErrPlain, nil},
		{":80", ErrPlain, nil},
		{"[::1%lo]:0", ErrPlain, nil},
		{"unix:/run/a.sock", ErrPlain, errAddress},
		{"localhost:80", ErrPlain, errAddress},
		{"127.0.0.1", ErrPlain, errAddress},
	} {
		if plain, with := CheckAddress(c.address, true), CheckAddress(c.address, false); plain != c.plain || with != c.with {
			t.Errorf("%s: %v in plain text and %v with a certificate, want %v and %v", c.address, plain, with, c.plain, c.with)
		}
	}
}
