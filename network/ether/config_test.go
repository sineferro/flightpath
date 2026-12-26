// SPDX-License-Identifier: Apache-2.0

package ether

import (
	"reflect"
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
	engine := c.engine(clock{})
	if engine.Clock != (clock{}) {
		t.Errorf("the site's clock is not the engine's, which is %v", engine.Clock)
	}
	of, is := reflect.ValueOf(c), reflect.ValueOf(engine)
	for i := range of.NumField() {
		name, want := of.Type().Field(i).Name, of.Field(i)
		got := is.FieldByName(name)
		if want.IsZero() || !got.IsValid() || got.IsZero() || want.Kind() == reflect.String && got.String() != want.String() ||
			want.Kind() == reflect.Slice && !reflect.DeepEqual(got.Index(0).Interface(), want.Index(0).Interface().(Pattern).of) {
			t.Errorf("%s is %v, and the engine has %v", name, want, got)
		}
	}
}
