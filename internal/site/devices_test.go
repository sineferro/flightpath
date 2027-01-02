// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
)

// withDevice is a site whose enclosure a is a device of its one network.
func withDevice(t *testing.T, parent bool, test func(*Site, *engine)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}})
		if err != nil {
			t.Fatal(err)
		}
		e := &engine{end: make(chan error)}
		n, report := network.New(network.Site{Source: cables}, e, nil)
		e.Report = report
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		c := Config{Cables: cables, HasPort: func(_, _ fabric.End) bool { return true },
			Networks: []Member{{Name: "n", Kind: Ethernet, Network: n, At: func() At { return At{} }, Devices: []string{"a"}}}}
		if parent {
			c.Parent = NewParent(clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)), time.Hour)
			c.Clock = c.Parent.Time
		}
		ctx, cancel := context.WithCancel(t.Context())
		s := New(ctx, c)
		synctest.Wait()
		test(s, e)
		cancel()
		if err := errors.Join(s.Wait(), n.Close(context.Background())); err != nil {
			t.Error(err)
		}
	})
}

// A device is in its enclosure, each change of its state is an event, and one that failed is in why until it is accepted.
func TestADeviceIsToldOf(t *testing.T) {
	withDevice(t, false, func(s *Site, e *engine) {
		state := func() *fabricapi.Device { return s.State().Enclosures["a"].Device }
		if got := state(); got == nil || got.State != "off" {
			t.Fatalf("before the network has said anything: %+v", got)
		}
		if s.State().Enclosures["s"].Device != nil {
			t.Error("s is no device")
		}
		seq := s.State().Seq
		reached := map[string]fabric.Forward{"ssh": {Address: "h:1", Protocol: "tcp"}}
		ready := network.Device{State: "ready", Accelerator: "kvm", Console: "/c", Management: reached}
		for _, d := range []network.Device{{State: "booting", Accelerator: "kvm"}, ready, ready} {
			e.Devices(map[string]network.Device{"a": d})
			synctest.Wait()
		}
		want := fabricapi.Device{State: "ready", Accelerator: "kvm", Console: "/c", Management: reached}
		if got := state(); !reflect.DeepEqual(*got, want) {
			t.Errorf("got %+v", got)
		}
		e.Devices(map[string]network.Device{"a": {State: "failed", Why: "its QEMU ended"}})
		synctest.Wait()
		var got []string
		for _, ev := range s.After(seq, 100).Events {
			got = append(got, ev.Kind+" "+ev.Key+" "+ev.Value+" "+ev.Error)
		}
		wantEvents := []string{"device a booting ", "device a ready ", "device a failed its QEMU ended",
			"device-failed a  its QEMU ended"}
		if !slices.Equal(got, wantEvents) {
			t.Errorf("events %q", got)
		}
		at := s.State()
		if !slices.Equal(at.Why, []string{DeviceFailed}) {
			t.Errorf("why %q", at.Why)
		}
		if why := s.Accept(at.Seq); len(why) != 0 {
			t.Errorf("once accepted: %q", why)
		}
		// A network that is down runs none.
		e.end <- errors.New("broken")
		synctest.Wait()
		if got := state(); got.State != "off" || got.Console != "" {
			t.Errorf("of a network that failed: %+v", got)
		}
	})
}

func TestASiteWithDevicesIsInNoSnapshot(t *testing.T) {
	withDevice(t, false, func(s *Site, _ *engine) {
		file := filepath.Join(t.TempDir(), "f")
		_, taken := s.Snapshot(file, "")
		_, _, bytes := s.SnapshotBytes("")
		_, restored := s.Restore(file)
		_, checked := s.CheckRestore(file)
		for name, err := range map[string]error{"snapshot": taken, "as bytes": bytes, "restore": restored, "check": checked} {
			if !errors.Is(err, ErrDevices) || Reason(err) != "devices" {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}

func TestASiteWithDevicesGoesByTheRealTime(t *testing.T) {
	withDevice(t, true, func(s *Site, _ *engine) {
		at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
		line := fabricapi.Line{Number: 1, Epoch: at, Site: at, Scale: 1}
		if err := s.SetLine(line); err != nil {
			t.Fatal(err)
		}
		for _, scale := range []float64{0, 2} {
			if err := s.SetLine(fabricapi.Line{Number: 2, Epoch: at, Site: at, Scale: scale}); !errors.Is(err, ErrDevices) {
				t.Errorf("scale %v: %v", scale, err)
			}
		}
		if s.Scale() != 1 {
			t.Errorf("the last line does not stay: %v", s.Scale())
		}
	})
}
