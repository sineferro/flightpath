// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"net"
	"reflect"
	"testing"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

func TestTheFaultEndsWithThePower(t *testing.T) {
	const name = "a"
	is := func(on bool) fabric.State {
		return fabric.State{Enclosures: map[string]fabric.Enclosure{name: {Powered: on}}}
	}
	told := make(chan []fabric.Fault, 9)
	g := New(func(all []fabric.Fault) { told <- all })
	if err := g.Set(true); err != fabric.ErrNoAPI {
		t.Error("nothing is served yet, and it says", err)
	}
	src, ctx := fabric.NewBoard(is(true)), standin.Context(t)
	ctx, cancel := context.WithCancel(ctx)
	began, over := make(chan struct{}), make(chan error, 1)
	address := isolate.Loopback()
	go func() {
		over <- g.Serve(ctx, src, name, address, func() { close(began) }, func(ctx context.Context, l net.Listener) error {
			defer l.Close()
			<-ctx.Done()
			return nil
		})
	}()
	await.Within(t, began, "its begin")
	for range 2 {
		if err := g.Set(true); err != nil {
			t.Error(err)
		}
	}
	down := []fabric.Fault{{Kind: fabric.APIDown}}
	if all := await.Within(t, told, "the fault"); !reflect.DeepEqual(all, down) || len(told) > 0 {
		t.Error("the faults are", all, "and more:", len(told))
	}
	src.Set(is(false))
	if all := await.Within(t, told, "its end"); all != nil {
		t.Error("without power there is", all)
	}
	if err := g.Set(true); err != fabric.ErrNoAPI {
		t.Error("without power it says", err)
	}
	cancel()
	if err := await.Within(t, over, "the end"); err != nil {
		t.Error(err)
	}
}
