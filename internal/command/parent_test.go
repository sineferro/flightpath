// SPDX-License-Identifier: Apache-2.0

package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/nmxc/gpuid"
)

// factsOf is all of the Ethernet of three hosts, with the cable of host-1 as said and the power of host-3.
func factsOf(number int, up, power bool) string {
	var links, boxes []string
	for i := 1; i <= 3; i++ {
		on := i < 3 || power
		links = append(links, fmt.Sprintf(`{"a": "host-%d/eth0", "b": "mgmt-leaf-1/swp%d", "out": %t}`, i, i, i == 1 && !up))
		boxes = append(boxes, fmt.Sprintf(`"host-%d": {"powered": %t, "life": 1}`, i, on))
	}
	boxes = append(boxes, `"mgmt-leaf-1": {"powered": true}`)
	return fmt.Sprintf(`{"number": %d, "state": {"links": [%s], "enclosures": {%s}}}`, number, strings.Join(links, ", "),
		strings.Join(boxes, ", "))
}

func TestAParentSetsTheFacts(t *testing.T) {
	d := drive(t, true)
	d.args = append(d.args, "--driven")
	defer d.start()()
	if s := d.status(); s["mode"] != "driven" || s["valid"] != true {
		t.Fatal("not driven and in order", s["mode"], s["why"])
	}
	first := d.does("POST", "/v0/facts/set", factsOf(1, false, false))
	if want := (object{"number": 1.0, "settled": object{"mgmt": true}}); !reflect.DeepEqual(first, want) {
		t.Errorf("the answer is %v, want %v", first, want)
	}
	s := d.status()
	links := s["facts"].(object)["links"].([]any)
	if links[0].(object)["up"] != false || links[1].(object)["up"] != true || links[2].(object)["up"] != false {
		t.Error("the cables are not as set", links)
	}
	if of := s["enclosures"].(object)["host-3"].(object); of["powered"] != false || of["life"] != 1.0 {
		t.Error("host-3 is not as set", of)
	}
	seq := d.seq()
	if again := d.does("POST", "/v0/facts/set", factsOf(1, false, false)); !reflect.DeepEqual(again, first) {
		t.Error("the same again has another answer", again)
	}
	if d.seq() != seq {
		t.Error("the same again was done again")
	}
	for _, body := range []string{factsOf(1, true, true), factsOf(3, true, true), factsOf(0, true, true)} {
		code, answer := d.call("POST", "/v0/facts/set", body)
		if code != 409 || answer["reason"] != "out-of-step" || answer["expected"] != 2.0 {
			t.Error(body, code, answer)
		}
	}
	// A state that is refused takes no number.
	d.refused("POST", "/v0/facts/set", strings.ReplaceAll(factsOf(2, true, true), "host-1/", "host-9/"), 409, "other-site")
	d.refused("POST", "/v0/facts/set", strings.Replace(factsOf(2, true, true), `"out": false`,
		`"out": false, "to": "mgmt-leaf-1/swp2"`, 1), 409, "conflict")
	d.refused("POST", "/v0/facts/set", strings.Replace(factsOf(2, true, true), `"out": false`,
		`"out": false, "loss": 2`, 1), 400, "bad-body")
	d.does("POST", "/v0/facts/set", factsOf(2, true, true))
	for path, body := range map[string]string{
		"/v0/facts/path":   `{"path": "host-1/eth0", "out": true}`,
		"/v0/facts/link":   `{"link": "host-1/eth0", "loss": 0.1}`,
		"/v0/facts/feed":   `{"feed": "host-1", "on": false}`,
		"/v0/schedule/add": `{"act": "facts-feed", "body": {"feed": "host-1", "on": false}, "after": "1s"}`,
	} {
		d.refused("POST", path, body, 409, "driven")
	}
}

func TestAFreeRunTakesNoFacts(t *testing.T) {
	d := drive(t, true)
	defer d.start()()
	if s := d.status(); s["mode"] != "free" {
		t.Error("the mode is", s["mode"])
	}
	d.refused("POST", "/v0/facts/set", factsOf(1, true, true), 409, "free")
}

func TestAParentThatIsSilent(t *testing.T) {
	d := drive(t, true)
	d.args = append(d.args, "--driven", "--no-parent-after", "1ns")
	defer d.start()()
	if s := d.status(); s["valid"] != false || !reflect.DeepEqual(s["why"], []any{"no-parent"}) {
		t.Error("why is", s["why"])
	}
}

func TestAParentSetsTheLineOfTime(t *testing.T) {
	d := drive(t, true)
	d.args = append(d.args, "--driven")
	defer d.start()()
	const at = `"epoch": "2026-01-01T00:00:00Z", "site": "2001-02-03T04:05:06Z", "scale": 0`
	want := object{"now": "2001-02-03T04:05:06Z", "scale": 0.0}
	if got := d.does("POST", "/v0/clock/line", `{"number": 5, `+at+`}`); !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
	if got := d.does("GET", "/v0/clock", ""); !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
	if s := d.status(); s["now"] != want["now"] || s["scale"] != 0.0 {
		t.Error(s["now"], s["scale"])
	}
	if got := d.does("POST", "/v0/clock/line", `{"number": 5, `+at+`}`); !reflect.DeepEqual(got, want) {
		t.Error("the same again:", got)
	}
	other := strings.Replace(at, "T04", "T05", 1)
	for _, number := range []int{5, 4} {
		code, answer := d.call("POST", "/v0/clock/line", fmt.Sprintf(`{"number": %d, %s}`, number, other))
		if code != 409 || answer["reason"] != "out-of-step" || answer["expected"] != 6.0 {
			t.Error(number, code, answer)
		}
	}
	fast := `{"number": 6, ` + strings.Replace(at, `"scale": 0`, `"scale": 5000`, 1) + `}`
	d.refused("POST", "/v0/clock/line", fast, 400, "bad-body")
}

func TestAFreeRunKeepsItsClock(t *testing.T) {
	d := drive(t, true)
	defer d.start()()
	d.refused("POST", "/v0/clock/line",
		`{"number": 1, "epoch": "2026-01-01T00:00:00Z", "site": "2026-01-01T00:00:00Z", "scale": 2}`, 409, "free")
}

// A snapshot can go with the answer and come with the request, and a restore does not set what a parent sets.
func TestASnapshotInTheCall(t *testing.T) {
	d := drive(t, true)
	d.args = append(d.args, "--driven")
	defer d.start()()
	d.does("POST", "/v0/facts/set", factsOf(1, true, true))
	id := d.does("POST", "/v0/networks/hold", "")["id"]
	taken := d.does("POST", "/v0/snapshot", fmt.Sprintf(`{"hold": %q}`, id))
	d.does("POST", "/v0/networks/release", fmt.Sprintf(`{"id": %q}`, id))
	d.refused("POST", "/v0/snapshot", fmt.Sprintf(`{"hold": %q}`, id), 409, "not-held")
	body := fmt.Sprintf(`{"snapshot": %q}`, taken["snapshot"])
	d.does("POST", "/v0/facts/set", factsOf(2, false, true))
	seq := d.seq()
	d.does("POST", "/v0/restore/check", body)
	if d.seq() != seq {
		t.Error("a check changed something")
	}
	d.does("POST", "/v0/restore", body)
	if links := d.status()["facts"].(object)["links"].([]any); links[0].(object)["up"] != false {
		t.Error("a restore set the facts of the parent", links[0])
	}
	d.refused("POST", "/v0/restore/check", `{"snapshot": "bm9uZQ=="}`, 400, "not-snapshot")
	d.refused("POST", "/v0/restore", `{"snapshot": "bm9uZQ=="}`, 400, "not-snapshot")
	d.refused("POST", "/v0/restore", `{}`, 400, "bad-body")
	file := filepath.Join(t.TempDir(), "snapshot")
	d.does("POST", "/v0/snapshot", fmt.Sprintf(`{"file": %q}`, file))
	d.does("POST", "/v0/restore/check", fmt.Sprintf(`{"file": %q}`, file))
}

func TestAParentSaysWhereTheBMCsAre(t *testing.T) {
	bmc := standin.NewBMC(t, "host-1", map[string]string{"GPU_0": standin.GPU("0x2a")})
	of, err := gpuid.File(bmc.File)("host-1")
	if err != nil {
		t.Fatal(err)
	}
	d := &domain{driven: one(t, "nvlink", "nvl", threeHosts("nvl", "NVLink", 2), "--driven"), ctx: standin.Context(t)}
	d.start()
	d.untilGPU(0, unknown)
	var links []string
	boxes := []string{`"nvl-leaf-1": {"powered": true}`}
	for i := 1; i <= 3; i++ {
		links = append(links, fmt.Sprintf(`{"a": "host-%d/gpu0-nvlink0", "b": "nvl-leaf-1/p%d"}`, i, i))
		boxes = append(boxes, fmt.Sprintf(`"host-%d": {"powered": true}`, i))
	}
	d.does("POST", "/v0/facts/set", fmt.Sprintf(`{"number": 1, "state": {"links": [%s], "enclosures": {%s}, `+
		`"nvlink": {"bmcs": {"host-1": {"redfish": %q, "user": %q, "password": %q}}}}}`, strings.Join(links, ", "),
		strings.Join(boxes, ", "), of.Redfish, of.User, of.Password))
	d.untilGPU(0x2a, healthy)
	if _, raw := d.send("GET", "/v0/status", ""); strings.Contains(string(raw), of.Redfish) {
		t.Error("the status says where the BMC is")
	}
}

// A parent by the client: all that a program with the networks inside does with them.
func TestTheClient(t *testing.T) {
	d := drive(t, true)
	d.args = append(d.args, "--driven")
	defer d.start()()
	ctx := standin.Context(t)
	c, err := fabricapi.Dial(d.api, func() string { return d.token }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := c.Status(ctx)
	must(err)
	if s.Mode != "driven" || s.Networks["mgmt"].Kind != "ethernet" {
		t.Fatal(s.Mode, s.Networks)
	}
	var state fabricapi.SetFacts
	must(json.Unmarshal([]byte(factsOf(1, false, true)), &state))
	set, err := c.SetFacts(ctx, state)
	must(err)
	if !set.Settled["mgmt"] || set.Number != 1 {
		t.Error(set)
	}
	changes, err := c.Changes(ctx, s.Seq, time.Second)
	must(err)
	if !slices.ContainsFunc(changes.Events, func(e fabricapi.Event) bool { return e.Key == "link/host-1/eth0" }) {
		t.Error(changes.Events)
	}
	at := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	now, err := c.SetLine(ctx, fabricapi.Line{Number: 1, Epoch: at, Site: at})
	must(err)
	if !now.Now.Equal(at) || now.Scale != 0 {
		t.Error(now)
	}
	stop := fabric.Fault{Kind: fabric.SwitchStop, Of: "mgmt-leaf-1"}
	must(c.Fault(ctx, fabricapi.FaultAct{Network: "mgmt", Fault: stop, On: true}))
	must(c.Start(ctx, "mgmt"))
	hold, err := c.Hold(ctx)
	must(err)
	taken, err := c.Snapshot(ctx, hold.ID)
	must(err)
	must(c.Release(ctx, hold.ID))
	must(c.CheckRestore(ctx, taken.Snapshot))
	_, err = c.Restore(ctx, taken.Snapshot)
	must(err)
	_, err = c.Period(ctx, "mgmt")
	if no, is := errors.AsType[*fabricapi.Refused](err); !is || no.Reason != "no-limit" {
		t.Error(err)
	}
}
