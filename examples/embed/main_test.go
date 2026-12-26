// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
)

func Example() {
	if err := run(context.Background(), os.Stdout); err != nil {
		panic(err)
	}
	// Output:
	// all is well: true
	// the cable of host-1 is out: false
	// it is in again: true
	// leaf-2 passes nothing on: false
	// the network is up, with [{switch-stop leaf-2}]
	// it is mended: true
	// leaf-3 cannot fail: fabric: the network has no switch of this name with power
}

// moody is a network that fails at its first start.
type moody struct {
	network.Report
	runs int
}

func (m *moody) Run(ctx context.Context) error {
	if m.runs++; m.runs == 1 {
		return errFirst
	}
	m.Up()
	<-ctx.Done()
	return nil
}
func (*moody) Fail(context.Context, fabric.Fault) error { return nil }
func (*moody) Mend(context.Context, fabric.Fault) error { return nil }

var errFirst = errors.New("the first start fails")

func TestUntil(t *testing.T) {
	m := &moody{}
	n, report := network.New(network.Site{}, m, nil)
	m.Report = report
	defer n.Close(t.Context())
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	if err := until(t.Context(), n, network.Up); err != errFirst {
		t.Error("it failed, and that gives", err)
	}
	for again := n.Start(); again != nil; again = n.Start() { // it is told a moment before it can start
		if again != network.ErrEnding {
			t.Fatal(again)
		}
	}
	if err := until(t.Context(), n, network.Up); err != nil {
		t.Error("it is up, and that gives", err)
	}
}
