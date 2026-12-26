// SPDX-License-Identifier: Apache-2.0

package ib

import (
	"reflect"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband"
)

func TestTheEngineHasTheWholeConfig(t *testing.T) {
	at := fabric.End{Enclosure: "a", Port: "hca0"}
	c := Config{Ibsim: "1", Umad2sim: "2", OpenSM: "3", Dir: "4", Speed: "5", Manager: at, RoutingEngine: "7",
		SAQuery: "8", Adapter: func(fabric.End) bool { return true }, SwitchPort: func(fabric.End) (int, bool) { return 1, true },
		Data: Data{Listen: "6", Ports: []DataPort{{at, "02:00:00:00:00:00:71:01"}}}, QoS: true, Routes: true, UFM: &UFM{}}
	of, is := reflect.ValueOf(c), reflect.ValueOf(c.engine(&engine{}))
	if got, want := c.engine(&engine{}).Data, (infiniband.Data{Listen: "6",
		Ports: []infiniband.DataPort{{At: at, GUID: "02:00:00:00:00:00:71:01"}}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the engine has the data %+v, want %+v", got, want)
	}
	for i := range of.NumField() {
		name, want := of.Type().Field(i).Name, of.Field(i)
		if name == "UFM" {
			continue
		}
		got := is.FieldByName(name)
		if want.IsZero() || !got.IsValid() || got.IsZero() || want.Kind() == reflect.String && got.String() != want.String() {
			t.Errorf("%s is %v, and the engine has %v", name, want, got)
		}
	}
}
