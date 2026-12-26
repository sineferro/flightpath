// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/standin"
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
	l, err := net.Listen("tcp", standin.OwnAddress())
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
	standin.Wait(t, "its beginning", began)
	for range 2 {
		if c, err := net.Dial("tcp", address); err == nil {
			c.Close()
			t.Fatal("it listens without power")
		}
		src.set(true)
		standin.Wait(t, "the service", up)
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		src.set(false)
		standin.Wait(t, "the end of the service", down)
	}
	src.set(true)
	standin.Wait(t, "the service", up)
	src.set(true)
	cancel()
	standin.Wait(t, "the end of the service", down)
	if err := standin.Wait(t, "its end", over); err != nil {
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
	if err := standin.Wait(t, "its end", over); !errors.Is(err, held.ErrPanic) {
		t.Errorf("the service failed badly, and it gave %v", err)
	}
}
