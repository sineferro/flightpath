// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"
)

type clock struct{ fabric.Real }

func TestTheEngineHasTheWholeConfig(t *testing.T) {
	c, err := Settings{Taps: []string{"a/1=t"}, Sockets: []string{"a/2=s"}, UDP: []string{"a/3=:1"}, Remote: []string{"a/4"},
		RemoteListen: "l", Uplink: "s/swp1=u", Seed: 7}.Config("")
	if err != nil {
		t.Fatal(err)
	}
	c.Dir, c.SwitchPort = "d", func(fabric.End) bool { return true }
	c.Spine, c.Split = "h:1", &Split{fabric.Pods{"p": {"t"}}, "p",
		[]fabric.Link{{A: fabric.End{Enclosure: "s", Port: "1"}, B: fabric.End{Enclosure: "t", Port: "1"}}}}
	engine, err := c.engine(clock{})
	if err != nil {
		t.Fatal(err)
	}
	if engine.Clock != (clock{}) {
		t.Errorf("the site's clock is not the engine's, which is %v", engine.Clock)
	}
	of, is := reflect.ValueOf(c), reflect.ValueOf(engine)
	for i := range of.NumField() {
		name, want := of.Type().Field(i).Name, of.Field(i)
		// Spine is in what Split becomes, which is refused without it, and the devices become the Devices of each run.
		if name == "Spine" || name == "Devices" || name == "QEMU" {
			continue
		}
		got := is.FieldByName(name)
		if want.IsZero() || !got.IsValid() || got.IsZero() || want.Kind() == reflect.String && got.String() != want.String() ||
			want.Kind() == reflect.Slice && !reflect.DeepEqual(got.Index(0).Interface(), want.Index(0).Interface().(Pattern).of) {
			t.Errorf("%s is %v, and the engine has %v", name, want, got)
		}
	}
}

// A network in parts is refused where it cannot be split, and one in one piece has nobody listen for pods.
func TestTheEngineOfAPart(t *testing.T) {
	cables := []fabric.Link{{A: fabric.End{Enclosure: "a", Port: "swp1"}, B: fabric.End{Enclosure: "b", Port: "swp1"}}}
	both, one := fabric.Pods{"p": {"a"}, "q": {"b"}}, fabric.Pods{"p": {"a"}}
	for _, c := range []struct {
		Config
		says string
	}{
		{Config{Spine: "h:1", Split: &Split{both, "p", cables}}, "from the pod p to the pod q"},
		{Config{Split: &Split{one, "p", cables}}, "needs the address"},
		{Config{Spine: "h:1", Split: &Split{one, "q", cables}}, "ends in the part q"},
	} {
		if _, err := c.engine(nil); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%v, want %q", err, c.says)
		}
	}
	c := Config{Spine: "h:1", Listen: ":1"}
	if engine, err := c.engine(nil); err != nil || engine.Listen != "" {
		t.Errorf("whole, it listens at %q, %v", engine.Listen, err)
	}
	c.Split = &Split{one, fabric.Spine, cables}
	if engine, err := c.engine(nil); err != nil || engine.Listen != ":1" {
		t.Errorf("the spine listens at %q, %v", engine.Listen, err)
	}
}
