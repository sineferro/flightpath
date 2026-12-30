// SPDX-License-Identifier: Apache-2.0

package nvlink

import (
	"context"
	"errors"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/nmxc/gpuid"
)

// source panics once it is bad, as any code may that a network calls.
type source struct {
	*fabric.Board
	bad atomic.Bool
}

func (s *source) State() (fabric.State, <-chan struct{}) {
	if s.bad.Load() {
		panic("a source")
	}
	return s.Board.State()
}

func open(t *testing.T, change func(*Config)) (*Network, *source, error) {
	src := &source{Board: fabric.NewBoard(fabric.State{
		Links: []fabric.Link{{A: fabric.End{Enclosure: "tray", Port: "gpu0-nvlink0"},
			B: fabric.End{Enclosure: "sw", Port: "p0"}, Up: true}},
		Enclosures: map[string]fabric.Enclosure{"tray": {Powered: true}, "sw": {Powered: true}}})}
	c := Config{Dir: t.TempDir(), Address: isolate.Loopback(), GPUPort: regexp.MustCompile(`^gpu(\d+)-nvlink\d+$`),
		GPUProcessor: regexp.MustCompile(`^GPU_(\d+)$`),
		BMC:          func(string) (gpuid.BMC, error) { return gpuid.BMC{}, gpuid.ErrNoBMC }}
	if change != nil {
		change(&c)
	}
	n, err := Open(t.Context(), network.Site{Source: src}, c)
	if err == nil {
		t.Cleanup(func() { n.Close(context.Background()) })
	}
	return n, src, err
}

func until(t *testing.T, n *Network, want network.Phase) network.Status {
	t.Helper()
	for {
		s, changed := n.Status()
		if s.Phase == want {
			return s
		}
		if s.Phase == network.Failed {
			t.Fatal(s.Err)
		}
		await.Within(t, changed, "it is "+string(want))
	}
}

func start(t *testing.T, n *Network) {
	t.Helper()
	for err := n.Start(); err != nil; err = n.Start() {
		if err != network.ErrEnding {
			t.Fatal(err)
		}
	}
	until(t, n, network.Up)
}

func client(t *testing.T, n *Network) pb.NMX_ControllerClient {
	t.Helper()
	c, err := grpc.NewClient(n.NMXC(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return pb.NewNMX_ControllerClient(c)
}

// GRPC itself lets a panic in a call end the program.
func TestAPanicInACall(t *testing.T) {
	n, src, err := open(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	start(t, n)
	ctx := standin.Context(t)
	if _, err := client(t, n).GetGpuInfoList(ctx, &pb.GetGpuInfoListRequest{}); err != nil {
		t.Fatal(err)
	}
	src.bad.Store(true)
	_, err = client(t, n).GetGpuInfoList(ctx, &pb.GetGpuInfoListRequest{})
	if code := status.Code(err); code != codes.Internal && code != codes.Unavailable {
		t.Error(err)
	}
	for failed := false; !failed; {
		s, changed := n.Status()
		if failed = s.Phase == network.Failed; !failed {
			await.Within(t, changed, "it fails")
		} else if !errors.Is(s.Err, network.ErrPanic) {
			t.Error(s.Err)
		}
	}
	src.bad.Store(false)
	start(t, n)
	if _, err := client(t, n).GetGpuInfoList(ctx, &pb.GetGpuInfoListRequest{}, grpc.WaitForReady(true)); err != nil {
		t.Error(err)
	}
}

func TestTheAPIGoesDownAndWhatItOwnsStays(t *testing.T) {
	n, _, err := open(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	start(t, n)
	ctx, fault := standin.Context(t), fabric.Fault{Kind: fabric.APIDown}
	if _, err := client(t, n).CreatePartition(ctx, &pb.CreatePartitionRequest{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	saved := n.Save()
	if err := n.Fail(ctx, fabric.Fault{Kind: fabric.ManagerCrash}); err != fabric.ErrKind {
		t.Error(err)
	}
	if err := n.Fail(ctx, fault); err != nil {
		t.Fatal(err)
	}
	for err := error(nil); err == nil; {
		_, err = client(t, n).GetGpuInfoList(ctx, &pb.GetGpuInfoListRequest{})
	}
	if s, _ := n.Status(); s.Phase != network.Up || len(s.Faults) != 1 {
		t.Errorf("%+v", s)
	}
	if err := n.Mend(ctx, fault); err != nil {
		t.Fatal(err)
	}
	list, err := client(t, n).GetPartitionInfoList(ctx, &pb.GetPartitionInfoListRequest{}, grpc.WaitForReady(true))
	if err != nil || len(list.PartitionInfoList) != 1 {
		t.Error(list, err)
	}

	// Another program becomes it, with the domain's UUID.
	other, _, err := open(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Restore(ctx, saved); err != nil || other.e.partitions.ID() != n.e.partitions.ID() {
		t.Error("the domain is another,", err)
	}
	if string(other.Save()) != string(saved) {
		t.Errorf("it gives\n%s\nand was given\n%s", other.Save(), saved)
	}
}

func TestWhatOpenRefuses(t *testing.T) {
	for text, change := range map[string]func(*Config){
		"no link of the site ends at": func(c *Config) { c.Primary = "other" },
		"of a loopback address":       func(c *Config) { c.Address = "0.0.0.0:0" },
	} {
		if _, _, err := open(t, change); err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%v, want %q", err, text)
		}
	}
}

// Whoever switches the power off and then makes the fault is told of the power as it is, although the API follows it later.
func TestTheAPIIsNotDownWhereThereIsNoPower(t *testing.T) {
	n, src, err := open(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	start(t, n)
	for i := range 100 {
		on := i%2 == 0
		src.Set(fabric.State{Enclosures: map[string]fabric.Enclosure{"sw": {Powered: on}}})
		want := map[bool]error{false: fabric.ErrNoAPI}[on]
		if err := n.Fail(t.Context(), fabric.Fault{Kind: fabric.APIDown}); err != want {
			t.Fatalf("power %t: %v", on, err)
		}
	}
}

// Who fills in a Config by hand may leave out what Settings has a default for, and the BMCs.
func TestOpenHasTheDefaults(t *testing.T) {
	n, src, err := open(t, func(c *Config) { c.GPUPort, c.GPUProcessor, c.BMC = nil, nil, nil })
	if err != nil {
		t.Fatal(err)
	}
	start(t, n)
	state, _ := src.State()
	ctx := standin.Context(t)
	for n.e.ids.Of("tray", state.Enclosures["tray"].Run) == nil { // until the BMC was asked for
		if s, _ := n.Status(); s.Phase == network.Failed || ctx.Err() != nil {
			t.Fatal(s.Phase, s.Err)
		}
		runtime.Gosched()
	}
	if n.e.server.GPUPort.String() != DefaultGPUPort || n.e.server.Primary != "sw" {
		t.Errorf("the ports are %v, and the primary %s", n.e.server.GPUPort, n.e.server.Primary)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.GPUPort = regexp.MustCompile("^gpu") },
		func(c *Config) { c.GPUProcessor = regexp.MustCompile("^GPU") },
	} {
		if _, _, err := open(t, change); err == nil {
			t.Error("a port or a Processor without a number for the GPU is taken")
		}
	}
}
