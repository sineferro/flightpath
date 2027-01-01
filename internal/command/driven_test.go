// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/sineferro/libhootl/files/sealed"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
)

type object = map[string]any

// driven is a real flightpath and a driver of it, which holds each answer to the document that the program serves.
type driven struct {
	*testing.T
	args    []string
	ends    string // has the stand-in for ibsim end at the next cable that is pulled, once it is there
	api     string
	token   string
	client  http.Client
	doc     *jsonschema.Compiler
	trusted *issued // that signed the certificate of the API, nil for plain text
	known   *issued // the client's own certificate, nil for none
	paths   map[string]any
	log     io.Writer            // that of the test where it is nil
	ready   ready                // the line that the program printed
	at      map[string]site.At   // of the networks, by that line
	pid     int                  // of the program as it was started last
	joins   func()               // waits, once it has begun, until it is as a suite needs it. It may be nil
	end     func(syscall.Signal) // the same
}

type ready struct {
	API, TokenFile string
	Networks       map[string]site.At
}

// threeHosts is the file of a network of that name, with three hosts at one switch.
func threeHosts(network, technology string, lanes int) string {
	host, port := "hca0", "p"
	if technology == "NVLink" {
		host = "gpu0-nvlink0"
	} else if strings.HasPrefix(technology, "Ethernet ") {
		host, port = "eth0", "swp"
	}
	return fmt.Sprintf("apiVersion: flightpath/v0\nkind: Network\ntechnology: %s\nlanes: %d\nadapters: [{plane: 1}]\n"+
		"hosts: {\"host-{1..3}\": {}}\nswitches: {%s-leaf-1: {level: 1, plane: 1, ports: 4}}\n"+
		"cables: [{a: \"host-{1..3}/%s\", b: \"%[3]s-leaf-1/%[5]s{1..3}\"}]\n", technology, lanes, network, host, port)
}

// drive runs an Ethernet and an InfiniBand of three hosts, or with alone the Ethernet, on stand-ins for ibsim and OpenSM.
func drive(t *testing.T, alone bool) *driven {
	t.Helper()
	dir := isolate.SocketDir(t)
	t.Cleanup(func() { allKnown(t, filepath.Join(dir, "run")) })
	ibsim, opensm := standin.Programs(t)
	d := &driven{T: t, ends: filepath.Join(filepath.Dir(ibsim), "ends"), args: []string{"serve", "--dir",
		filepath.Join(dir, "run")}}
	if !alone {
		d.args = append(d.args, "--ibsim", ibsim, "--opensm", opensm, "--umad2sim", os.DevNull)
	}
	for _, n := range [][2]string{{"compute", threeHosts("compute", "NDR", 4)}, {"mgmt", threeHosts("mgmt", "Ethernet 25", 1)}} {
		if alone && n[0] != "mgmt" {
			continue
		}
		file := filepath.Join(dir, n[0]+".yaml")
		if err := os.WriteFile(file, []byte(n[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		d.args = append(d.args, file)
	}
	return d
}

// one is the network of a file by the command of its kind, with a short directory for the sockets. NMX-C is at an address that
// no other test takes, as it closes its port and takes it again.
func one(t *testing.T, command, name, text string, more ...string) *driven {
	t.Helper()
	dir := isolate.SocketDir(t)
	t.Cleanup(func() { allKnown(t, filepath.Join(dir, "run")) })
	file := filepath.Join(dir, name+".yaml")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{command, file, "--dir", filepath.Join(dir, "run")}
	if command == "nvlink" {
		args = append(args, "--nmxc-listen", isolate.Loopback())
	}
	return &driven{T: t, args: append(args, more...)}
}

func (d *driven) start() (stop func()) {
	d.Helper()
	if d.log == nil {
		d.log = d.Output()
	}
	d.ready = ready{}
	d.pid, d.end = launch(d.T, d.log, &d.ready, d.args...)
	d.at = d.ready.Networks
	stop = func() { d.end(syscall.SIGTERM) }
	token, err := os.ReadFile(d.ready.TokenFile)
	if err != nil {
		d.Fatal(err)
	}
	d.api = d.ready.API
	if path, is := strings.CutPrefix(d.ready.API, "unix:"); is {
		d.api = "http://socket"
		d.client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", path)
		}}
	}
	if d.trusted != nil {
		d.trust()
	}
	d.token, d.doc = strings.TrimSpace(string(token)), nil
	code, raw := d.send("GET", "/v0/openapi.json", "")
	all, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil || code != http.StatusOK {
		d.Fatal(code, err)
	}
	d.paths = all.(object)["paths"].(object)
	d.doc = jsonschema.NewCompiler()
	d.doc.DefaultDraft(jsonschema.Draft2020)
	for _, s := range all.(object)["components"].(object)["schemas"].(object) {
		s.(object)["additionalProperties"] = false // a client lets others pass, and here they would be nowhere described
	}
	if err := d.doc.AddResource("api.json", all); err != nil {
		d.Fatal(err)
	}
	return stop
}

// trust has the client connect anew, and take a certificate that trusted signed.
func (d *driven) trust() {
	d.Helper()
	config := &tls.Config{RootCAs: x509.NewCertPool()}
	config.RootCAs.AddCert(d.trusted.Certificate)
	if d.known != nil {
		own, err := tls.LoadX509KeyPair(d.known.cert, d.known.key)
		if err != nil {
			d.Fatal(err)
		}
		config.Certificates = []tls.Certificate{own}
	}
	d.client.Transport = &http.Transport{TLSClientConfig: config}
}

func (d *driven) send(method, path, body string) (code int, answer []byte) {
	d.Helper()
	r, err := http.NewRequestWithContext(standin.Context(d.T), method, d.api+path, strings.NewReader(body))
	if err != nil {
		d.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+d.token)
	answered, err := d.client.Do(r)
	if err != nil {
		d.Fatal(err)
	}
	defer answered.Body.Close()
	if answer, err = io.ReadAll(answered.Body); err != nil {
		d.Fatal(err)
	}
	return answered.StatusCode, answer
}

// call gives the answer to a call of the document, which it is held to.
func (d *driven) call(method, path, body string) (code int, answer object) {
	d.Helper()
	code, raw := d.send(method, path, body)
	bare, _, _ := strings.Cut(path, "?")
	for pattern := range d.paths {
		before, after, open := strings.Cut(pattern, "{")
		if _, rest, _ := strings.Cut(after, "}"); open && strings.HasPrefix(bare, before) && strings.HasSuffix(bare, rest) {
			bare = pattern
		}
	}
	says, _ := d.paths[bare].(object)[strings.ToLower(method)].(object)
	is, there := says["responses"].(object)[strconv.Itoa(code)].(object)
	if !there {
		d.Fatalf("%s %s: %d %s, which the document does not have", method, path, code, raw)
	}
	if is["content"] == nil {
		if len(raw) > 0 {
			d.Errorf("%s %s has a body, %s", method, path, raw)
		}
		return code, nil
	}
	schema := d.doc.MustCompile("api.json#/paths/" + strings.ReplaceAll(bare, "/", "~1") + "/" + strings.ToLower(method) +
		"/responses/" + strconv.Itoa(code) + "/content/application~1json/schema")
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err == nil {
		err = schema.Validate(v)
	}
	if err != nil {
		d.Errorf("%s %s is not as documented: %v\n%s", method, path, err, raw)
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		d.Fatal(err)
	}
	return code, answer
}

// does is a call that is answered with 200 or 204.
func (d *driven) does(method, path, body string) object {
	d.Helper()
	code, answer := d.call(method, path, body)
	if code/100 != 2 {
		d.Fatalf("%s %s %s: %d %v", method, path, body, code, answer)
	}
	return answer
}

// startAgain asks until what a failed network ran has ended, as its failure is told before that.
func (d *driven) startAgain(network string) {
	d.Helper()
	for limit := time.Now().Add(standin.Limit); ; {
		code, answer := d.call("POST", "/v0/networks/start", fmt.Sprintf(`{"network": %q}`, network))
		if code/100 == 2 {
			return
		}
		if answer["reason"] != "not-ended" || time.Now().After(limit) {
			d.Fatalf("%s is not started again: %d %v", network, code, answer)
		}
	}
}

func (d *driven) act(kind, body string) object {
	d.Helper()
	path := "/v0/facts/" + kind
	if kind == "fault" {
		path = "/v0/networks/fault"
	}
	return d.does("POST", path, body)
}

// later has an act done after a time, and gives its number.
func (d *driven) later(name, body, after string) any {
	d.Helper()
	return d.does("POST", "/v0/schedule/add", fmt.Sprintf(`{"act": %q, "body": %s, "after": %q}`, name, body, after))["id"]
}

// waiting is what the schedule has, and its time.
func (d *driven) waiting() (all []any, now string) {
	d.Helper()
	s := d.does("GET", "/v0/schedule", "")
	return s["entries"].([]any), s["now"].(string)
}

func (d *driven) refused(method, path, body string, status int, word string) {
	d.Helper()
	if code, answer := d.call(method, path, body); code != status || answer["reason"] != word {
		d.Errorf("%s %s %s: %d %v, want %d %s", method, path, body, code, answer, status, word)
	}
}

func (d *driven) status() object { d.Helper(); return d.does("GET", "/v0/status", "") }

func (d *driven) seq() int { d.Helper(); return int(d.status()["seq"].(float64)) }

// after is the events after a number, once there is one that is as said.
func (d *driven) after(seq int, what string, last func(object) bool) (all []object) {
	d.Helper()
	for limit := time.Now().Add(standin.Limit); time.Now().Before(limit); {
		answer := d.does("GET", fmt.Sprintf("/v0/changes?after=%d&wait=10s", seq), "")
		if answer["whole"] != true {
			d.Fatal("events are lost")
		}
		for _, e := range answer["changes"].([]any) {
			all = append(all, e.(object))
			if last(e.(object)) {
				return all
			}
		}
		seq = int(answer["seq"].(float64))
	}
	d.Fatal("there is no event of ", what)
	return nil
}

func keyed(key string) func(object) bool { return func(e object) bool { return e["key"] == key } }

// same is what of a status a restore or a refusal has to leave as it was.
func same(status object) object {
	at := object{}
	for _, name := range []string{"facts", "networks", "why"} {
		at[name] = status[name]
	}
	return at
}

// lay has the facts of a status as they are after an event.
func lay(facts object, networks object, e object) {
	key, _ := e["key"].(string) // which a restore has none of
	value := e["value"]
	kind, name, _ := strings.Cut(key, "/")
	switch {
	case e["kind"] == "network", e["kind"] == "network-failed":
		n := networks[key].(object)
		delete(n, "reason")
		delete(n, "error")
		if n["phase"] = value; e["kind"] == "network-failed" {
			n["phase"], n["reason"], n["error"], n["failures"] = "failed", value, e["error"], n["failures"].(float64)+1
		}
	case e["kind"] == "network-fault":
		network, fault, _ := strings.Cut(key, "/")
		word, of, _ := strings.Cut(fault, "/")
		is, n := object{"kind": word}, networks[network].(object)
		if of != "" {
			is["of"] = of
		}
		all := slices.DeleteFunc(n["faults"].([]any), func(f any) bool { return reflect.DeepEqual(f, any(is)) })
		if value == "on" {
			all = append(all, is)
		}
		n["faults"] = all
	case e["kind"] != "fact":
	case kind == "path":
		facts["paths"].(object)[name].(object)["out"] = value == "out"
	case kind == "feed":
		facts["feeds"].(object)[name].(object)["on"] = value == "on"
	case kind == "link":
		for _, l := range facts["links"].([]any) {
			if l := l.(object); l["a"] == name {
				l["up"] = value == "up"
				for _, member := range []string{"to", "loss", "delay"} {
					if delete(l, member); e[member] != nil {
						l[member] = e[member]
					}
				}
			}
		}
	}
}

// bare has no reasons of links, which a driver knows from the paths and the feeds.
func bare(facts object) object {
	for _, l := range facts["links"].([]any) {
		delete(l.(object), "why")
	}
	return facts
}

// The twelve are the contract of the operator APIs of this family of programs, by its names.
func TestDriven(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		alone bool
		test  func(*driven)
	}{
		{"state and changes are one", false, stateAndChanges},
		{"a lost change is told", true, func(d *driven) {
			if a := d.does("GET", "/v0/changes?after=1", ""); a["whole"] != false {
				d.Error("a number that is past the last:", a)
			}
			// Each is an event of the switch and one of each of its three cables. The newest 10000 are kept, or twice as many
			// at most.
			for i := range 5010 {
				d.act("feed", fmt.Sprintf(`{"feed": "mgmt-leaf-1", "on": %t}`, i%2 == 1))
			}
			if n := d.seq(); n < 4*5010 {
				d.Fatal("there were only", n, "events")
			}
			if a := d.does("GET", "/v0/changes?after=0", ""); a["whole"] != false {
				d.Error("dropped events are not told of")
			}
			if a := d.does("GET", fmt.Sprint("/v0/changes?after=", d.seq()-9000), ""); a["whole"] != true {
				d.Error("events are dropped too early")
			}
		}},
		{"a new run is seen", true, func(d *driven) {
			stop := d.start()
			first := d.status()["run"]
			if d.does("GET", "/v0/changes", "")["run"] != first {
				d.Error("the events are of another run than the status")
			}
			stop()
			d.start()
			if d.does("GET", "/v0/changes", "")["run"] == first {
				d.Error("the run is the same")
			}
		}},
		{"a repeat changes nothing", false, func(d *driven) {
			for _, act := range [][2]string{
				{"path", `{"path": "host-1/hca0", "out": true}`}, {"link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4"}`},
				{"link", `{"link": "host-1/eth0", "loss": 0.5}`}, {"link", `{"link": "host-1/eth0", "delay": "100ms"}`},
				{"feed", `{"feed": "host-2", "on": false}`},
				{"fault", `{"network": "compute", "kind": "manager-crash", "on": true}`},
			} {
				d.act(act[0], act[1])
				once := d.status()
				d.act(act[0], act[1])
				again := d.status()
				if again["seq"] != once["seq"] || !reflect.DeepEqual(same(once), same(again)) {
					d.Errorf("%v changes something once more", act)
				}
			}
		}},
		{"at its instant", true, atItsInstant},
		{"refused is unchanged", false, refusedIsUnchanged},
		{"a later act has an end", false, func(d *driven) {
			seq := d.seq()
			good := d.later("facts-path", `{"path": "host-1/hca0", "out": true}`, "500ms")
			bad := d.later("networks-fault", `{"network": "compute", "kind": "partition-lost", "of": "0x0007", "on": true}`,
				"600ms")
			if a := d.does("GET", fmt.Sprintf("/v0/changes?after=%d&wait=1m", seq), ""); len(a["changes"].([]any)) == 0 {
				d.Error("the wait is over before anything happens")
			}
			// Once an act is gone from the schedule, one look at the changes has all that came of it.
			for limit := time.Now().Add(standin.Limit); ; {
				if there, _ := d.waiting(); len(there) == 0 {
					break
				} else if time.Now().After(limit) {
					d.Fatal("there are still ", there)
				}
			}
			var all []object
			for _, e := range d.does("GET", fmt.Sprintf("/v0/changes?after=%d", seq), "")["changes"].([]any) {
				all = append(all, e.(object))
			}
			if len(all) == 0 {
				d.Fatal("the acts are gone, and nothing is told of them")
			}
			if e := all[0]; e["actId"] != good || e["key"] != "path/host-1/hca0" || e["value"] != "out" {
				d.Error("the act that was done:", e)
			}
			if e := all[len(all)-1]; e["actId"] != bad || e["value"] != "no-partition" ||
				e["key"] != "compute/partition-lost/0x0007" {
				d.Error("the act that was refused:", e)
			}
		}},
		{"taken back or too late", true, func(d *driven) {
			seq := d.seq()
			back := d.later("facts-path", `{"path": "host-1/eth0", "out": true}`, "1000s")
			fault := `{"network": "mgmt", "kind": "switch-stop", "of": "mgmt-leaf-1", "on": true}`
			d.later("networks-fault", fault, "1001s")
			var given any
			if err := json.Unmarshal([]byte(fault), &given); err != nil {
				d.Fatal(err)
			}
			all, _ := d.waiting()
			if w := all[1].(object); len(all) != 2 || w["act"] != "networks-fault" || !reflect.DeepEqual(w["body"], given) {
				d.Errorf("there wait %v", all)
			}
			done := d.later("facts-path", `{"path": "host-2/eth0", "out": true}`, "100ms")
			d.does("POST", "/v0/schedule/clear", fmt.Sprintf(`{"id": %v}`, back))
			for _, e := range d.after(seq, "the second act", keyed("link/host-2/eth0")) {
				if e["actId"] != done {
					d.Error("an act was done that was taken back:", e)
				}
			}
			for _, id := range []any{back, done} {
				d.refused("POST", "/v0/schedule/clear", fmt.Sprintf(`{"id": %v}`, id), http.StatusConflict, "not-pending")
			}
			d.refused("POST", "/v0/schedule/clear", `{"id": 99}`, http.StatusBadRequest, "no-entry")
			d.does("POST", "/v0/schedule/clear", `{"all": true}`)
			if all, _ := d.waiting(); len(all) > 0 {
				d.Errorf("after all were taken back there wait %v", all)
			}
		}},
		{"a snapshot is an instant", false, aSnapshotIsAnInstant},
		{"a bad snapshot changes nothing", false, func(d *driven) {
			d.act("path", `{"path": "host-1/hca0", "out": true}`)
			good := filepath.Join(d.TempDir(), "good")
			d.does("POST", "/v0/snapshot", fmt.Sprintf(`{"file": %q}`, good))
			d.refused("POST", "/v0/snapshot", fmt.Sprintf(`{"file": %q}`, good), http.StatusConflict, "exists")
			d.act("path", `{"path": "host-1/hca0", "out": false}`)
			form := sealed.Format{Program: "flightpath", Kind: "Snapshot", Version: 1, Most: 1 << 20}
			whole, err := os.ReadFile(good)
			if err != nil {
				d.Fatal(err)
			}
			state, err := form.Read(good)
			if err != nil {
				d.Fatal(err)
			}
			before := d.status()
			for _, c := range []struct {
				text     []byte // the whole file, or its state, which is then sealed again
				from, to string
				status   int
				word     string
			}{
				{whole, string(whole[len(whole)/2:]), "", http.StatusBadRequest, "not-snapshot"},
				{whole, "host-3", "host-9", http.StatusBadRequest, "not-snapshot"},
				{whole, " Snapshot ", " Network ", http.StatusBadRequest, "not-snapshot"},
				{whole, " Snapshot 1 ", " Snapshot 2 ", http.StatusBadRequest, "other-version"},
				{whole, string(whole[:bytes.IndexByte(whole, '\n')+1]), "", http.StatusBadRequest, "not-snapshot"},
				{state, `\"format\": 1`, `\"format\": 9`, http.StatusBadRequest, "not-snapshot"},
				{state, "host-3", "host-9", http.StatusConflict, "other-site"},
				{state, `"compute":`, `"another":`, http.StatusConflict, "other-site"},
				{state, `"doubts":`, `"more":1,"doubts":`, http.StatusBadRequest, "not-snapshot"},
			} {
				bad := filepath.Join(d.TempDir(), "bad")
				changed := bytes.ReplaceAll(c.text, []byte(c.from), []byte(c.to))
				if bytes.Equal(changed, c.text) {
					d.Fatalf("%s is not in %s", c.from, c.text)
				}
				if &c.text[0] == &whole[0] {
					err = os.WriteFile(bad, changed, 0o600)
				} else {
					err = form.New(bad, func() ([]byte, error) { return changed, nil })
				}
				if err != nil {
					d.Fatal(err)
				}
				d.refused("POST", "/v0/restore", fmt.Sprintf(`{"file": %q}`, bad), c.status, c.word)
			}
			d.refused("POST", "/v0/restore", `{"file": "/nowhere/at/all"}`, http.StatusNotFound, "no-file")
			if after := d.status(); after["seq"] != before["seq"] || !reflect.DeepEqual(same(before), same(after)) {
				d.Errorf("it was\n%v\nand is\n%v", before, after)
			}
		}},
		{"what went wrong is told", false, whatWentWrong},
		{"a lack is said", true, func(d *driven) {
			before := d.seq()
			for _, path := range []string{"/v0/clock/scale", "/v0/facts/leak", "/v0/facts/enclosure"} {
				if code, raw := d.send("POST", path, "{}"); code != http.StatusNotFound ||
					string(raw) != `{"reason":"no-route"}` {
					d.Errorf("%s: %d %s", path, code, raw)
				}
			}
			if code, raw := d.send("POST", "/v0/clock", "{}"); code != http.StatusMethodNotAllowed ||
				string(raw) != `{"reason":"no-method"}` {
				d.Errorf("%d %s", code, raw)
			}
			d.refused("POST", "/v0/networks/fault", `{"network": "mgmt", "kind": "manager-crash", "on": true}`,
				http.StatusConflict, "no-fault")
			if now := d.seq(); now != before {
				d.Error("something changed")
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := drive(t, c.alone)
			if c.name != "a new run is seen" { // which starts it by itself
				d.start()
			}
			c.test(d)
		})
	}
}

func stateAndChanges(d *driven) {
	was := d.status()
	for _, act := range [][2]string{
		{"path", `{"path": "host-1/hca0", "out": true}`}, {"link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4"}`},
		{"link", `{"link": "host-2/eth0", "loss": 0.5}`}, {"link", `{"link": "host-2/eth0", "delay": "250ms"}`},
		{"fault", `{"network": "compute", "kind": "manager-crash", "on": true}`}, {"feed", `{"feed": "host-3", "on": false}`},
		{"feed", `{"feed": "mgmt-leaf-1", "on": false}`}, {"path", `{"path": "host-1/hca0", "out": false}`},
	} {
		d.act(act[0], act[1])
	}
	facts, networks := was["facts"].(object), was["networks"].(object)
	answer := d.does("GET", fmt.Sprintf("/v0/changes?after=%v", was["seq"]), "")
	for _, e := range answer["changes"].([]any) {
		lay(facts, networks, e.(object))
	}
	now := d.status()
	if answer["whole"] != true || answer["seq"] != now["seq"] {
		d.Error("there is more than", answer)
	}
	if want := bare(now["facts"].(object)); !reflect.DeepEqual(facts, want) || !reflect.DeepEqual(networks, now["networks"]) {
		d.Errorf("the events make\n%v\n%v\nof it, and it is\n%v\n%v", facts, networks, want, now["networks"])
	}
}

// The clock of flightpath cannot stand, so the acts are for instants that are near.
func atItsInstant(d *driven) {
	begin := d.status()
	now, err := time.Parse(time.RFC3339, begin["now"].(string))
	if err != nil {
		d.Fatal(err)
	}
	at := map[string]time.Time{}
	for _, host := range []int{3, 1, 2} {
		path := fmt.Sprintf("host-%d/eth0", host)
		at["path/"+path] = now.Add(3*time.Second + time.Duration(host)*50*time.Millisecond)
		d.does("POST", "/v0/schedule/add", fmt.Sprintf(`{"act": "facts-path", "body": {"path": %q, "out": true}, "at": %q}`,
			path, at["path/"+path].Format(time.RFC3339Nano)))
	}
	var order []string
	for _, e := range d.after(int(begin["seq"].(float64)), "the last act", keyed("path/host-3/eth0")) {
		key := e["key"].(string)
		if !strings.HasPrefix(key, "path/") {
			continue
		}
		order = append(order, key)
		if when, err := time.Parse(time.RFC3339, e["at"].(string)); err != nil || when.Before(at[key]) {
			d.Errorf("%s is due at %v, and was done at %v, %v", key, at[key], when, err)
		}
	}
	if !slices.IsSortedFunc(order, cmp.Compare[string]) || len(order) != 3 {
		d.Error("they are done in the order", order)
	}
}

func refusedIsUnchanged(d *driven) {
	before := d.status()
	const pull = `"act": "facts-path", "body": {"path": "host-1/eth0", "out": true}`
	for _, c := range []struct {
		path, body string
		status     int
		word       string
	}{
		{"facts/path", `{"path": "host-9/eth0", "out": true}`, 400, "invalid"},
		{"facts/path", `{"path": "host-1/eth0"}`, 400, "bad-body"},
		{"facts/path", `{"path": "host-1/eth0", "out": null}`, 400, "bad-body"},
		{"facts/path", `{"path": "host-1/eth0", "out": true, "more": 1}`, 400, "bad-body"},
		{"facts/path", `{"path": "host-1/eth0", "out": true, "after": "1s"}`, 400, "bad-body"},
		{"schedule/add", `{` + pull + `, "at": "2100-01-01T00:00:00Z", "after": "1s"}`, 400, "bad-body"},
		{"schedule/add", `{` + pull + `}`, 400, "bad-body"},
		{"schedule/add", `{` + pull + `, "at": "2000-01-01T00:00:00Z"}`, 400, "past"},
		{"schedule/add", `{` + pull + `, "after": "-1s"}`, 400, "past"},
		{"schedule/add", `{` + pull + `, "at": "soon"}`, 400, "bad-body"},
		{"schedule/add", `{` + pull + `, "after": "soon"}`, 400, "bad-body"},
		{"schedule/add", `{` + pull + `, "after": 1}`, 400, "bad-body"},
		{"schedule/add", `{"act": "facts-path", "body": {"path": "host-1/eth0"}, "after": "9s"}`, 400, "bad-body"},
		{"schedule/add", `{"act": "facts-path", "body": {"path": "host-9/eth0", "out": true}, "after": "9s"}`, 400,
			"invalid"},
		{"schedule/add", `{"act": "facts-link", "body": {"link": "host-1/eth0", "delay": "5"}, "after": "9s"}`, 400,
			"bad-body"},
		{"schedule/add", `{"act": "facts-link", "body": {"link": "host-1/eth0", "delay": 5}, "after": "9s"}`, 400, "bad-body"},
		{"schedule/add", `{"act": "snapshot", "body": {"file": "/tmp/x"}, "after": "9s"}`, 400, "no-act"},
		{"facts/path", `{"path": "host-1/eth0", "out": true` + strings.Repeat(" ", 64<<10) + "}", 413, "too-large"},
		{"facts/link", `{"link": "host-9/eth0", "loss": 1}`, 400, "invalid"},
		{"facts/link", `{"link": "host-1/eth0"}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "loss": 0, "delay": "0s"}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4", "loss": 0.5}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "loss": 1.5}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "delay": "1h0m1s"}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "delay": "-1ms"}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "delay": "5"}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "delay": 5}`, 400, "bad-body"},
		{"facts/link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp5"}`, 400, "invalid"},
		{"facts/link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp2"}`, 409, "conflict"},
		{"facts/link", `{"link": "host-1/eth0", "to": "nowhere"}`, 400, "invalid"},
		{"facts/feed", `{"feed": "leaf-1", "on": false}`, 400, "invalid"},
		{"networks/fault", `{"network": "storage", "kind": "manager-crash", "on": true}`, 400, "invalid"},
		{"networks/fault", `{"network": "compute", "kind": "fire", "on": true}`, 400, "bad-body"},
		{"networks/fault", `{"network": "mgmt", "kind": "switch-stop", "of": "mgmt-leaf-9", "on": true}`, 409, "no-switch"},
		{"networks/fault", `{"network": "compute", "kind": "api-down", "on": true}`, 409, "no-api"},
		{"networks/period", `{"network": "compute"}`, 409, "no-limit"},
		{"networks/period", `{"network": "mgmt"}`, 409, "no-limit"},
		{"networks/period", `{"network": "storage"}`, 400, "invalid"},
		{"networks/start", `{"network": "storage"}`, 400, "invalid"},
		{"networks/start", `{}`, 400, "bad-body"},
		{"accept", `{"run": "another", "seq": 1}`, 409, "other-run"},
		{"snapshot", `{"file": "here"}`, 400, "bad-body"},
		{"snapshot", `{"file": "/nowhere/at/all"}`, 404, "no-file"},
	} {
		d.refused("POST", "/v0/"+c.path, c.body, c.status, c.word)
	}
	for _, query := range []string{"after=x", "max=0", "wait=61s", "wait=-1s", "wait=10", "more=1", "after=1&after=2", "after="} {
		d.refused("GET", "/v0/changes?"+query, "", 400, "bad-body")
	}
	d.refused("POST", "/v0/schedule/clear", `{"id": "x"}`, 400, "bad-body")
	d.refused("POST", "/v0/schedule/clear", `{"all": false}`, 400, "bad-body")
	if after := d.status(); after["seq"] != before["seq"] || !reflect.DeepEqual(same(before), same(after)) {
		d.Errorf("it was\n%v\nand is\n%v", before, after)
	}
	token := d.token
	d.token = "another"
	if code, raw := d.send("GET", "/v0/status", ""); code != http.StatusUnauthorized || len(raw) > 0 {
		d.Errorf("without the token: %d %s", code, raw)
	}
	d.token = token
}

func aSnapshotIsAnInstant(d *driven) {
	stop := func() {}
	file := filepath.Join(d.TempDir(), "snapshot")
	for _, act := range [][2]string{
		{"path", `{"path": "host-1/hca0", "out": true}`}, {"link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4"}`},
		{"link", `{"link": "host-2/eth0", "delay": "250ms"}`}, {"feed", `{"feed": "host-3", "on": false}`},
		{"path", `{"path": "host-3/eth0", "out": true}`}, // which tells it from one that only has no power
		{"fault", `{"network": "compute", "kind": "manager-crash", "on": true}`},
	} {
		d.act(act[0], act[1])
	}
	waits := d.later("facts-feed", `{"feed": "host-2", "on": false}`, "1000s")
	saved := d.status()
	left := func() time.Duration {
		d.Helper()
		all, at := d.waiting()
		if len(all) != 1 || all[0].(object)["id"] != waits {
			d.Fatal("what waits is ", all)
		}
		now, err := time.Parse(time.RFC3339, at)
		due, err2 := time.Parse(time.RFC3339, all[0].(object)["due"].(string))
		if err != nil || err2 != nil {
			d.Fatal(err, err2)
		}
		return due.Sub(now)
	}
	was := left() // before the snapshot, which has less
	taken := d.does("POST", "/v0/snapshot", fmt.Sprintf(`{"file": %q}`, file))
	instant := func(of object, name string) time.Time {
		d.Helper()
		at, err := time.Parse(time.RFC3339, fmt.Sprint(of[name]))
		if err != nil {
			d.Fatal(err)
		}
		return at
	}
	number := func(of object) float64 { return of["seq"].(float64) }
	if at, next := instant(taken, "at"), d.status(); number(taken) < number(saved) || number(taken) > number(next) ||
		at.Before(instant(saved, "now")) || at.After(instant(taken, "now")) {
		d.Errorf("the snapshot is %v, and the status\n%v before it and\n%v after", taken, saved, next)
	}
	d.act("fault", `{"network": "compute", "kind": "manager-crash", "on": false}`)
	d.act("feed", `{"feed": "host-3", "on": true}`)
	d.act("path", `{"path": "host-1/hca0", "out": false}`)
	d.does("POST", "/v0/schedule/clear", fmt.Sprintf(`{"id": %v}`, waits))
	for _, run := range []string{"this run", "a new run"} {
		if run == "a new run" {
			// A second process of the same files, in a directory of its own.
			d.args[2] += "2"
			stop = d.start()
		}
		before := d.status()
		d.does("POST", "/v0/restore", fmt.Sprintf(`{"file": %q}`, file))
		now := d.status()
		for _, s := range []object{saved, now} {
			for _, n := range s["networks"].(object) {
				for _, at := range []string{"ethernet", "infiniband", "nvlink"} {
					delete(n.(object), at) // which is of the process
				}
			}
		}
		if !reflect.DeepEqual(same(saved), same(now)) {
			d.Errorf("%s: it was\n%v\nand is\n%v", run, same(saved), same(now))
		}
		if l := left(); l > was || l < was-time.Minute {
			d.Errorf("%s: %v are left of %v", run, l, was)
		}
		next := d.later("facts-path", `{"path": "host-1/eth0", "out": false}`, "1000s")
		if next == waits {
			d.Errorf("%s: two acts have the number %v", run, next)
		}
		if now["now"].(string) < before["now"].(string) {
			d.Errorf("%s: the time went back", run)
		}
		facts, networks := before["facts"].(object), before["networks"].(object)
		for _, e := range d.does("GET", fmt.Sprintf("/v0/changes?after=%v", before["seq"]), "")["changes"].([]any) {
			lay(facts, networks, e.(object))
		}
		if want := bare(now["facts"].(object)); !reflect.DeepEqual(bare(facts), want) {
			d.Errorf("%s: the events make\n%v\nof it, and it is\n%v", run, facts, want)
		}
	}
	stop()
}

func whatWentWrong(d *driven) {
	if s := d.status(); s["valid"] != true || len(s["why"].([]any)) > 0 {
		d.Fatal("at first it is", s["why"])
	}
	if err := os.WriteFile(d.ends, nil, 0o600); err != nil {
		d.Fatal(err)
	}
	seq := d.seq()
	d.act("path", `{"path": "host-1/hca0", "out": true}`)
	d.after(seq, "the end of ibsim", func(e object) bool { return e["kind"] == "network-failed" && e["value"] == "ended" })
	why := func(want ...any) object {
		d.Helper()
		s := d.status()
		if got := s["why"].([]any); !reflect.DeepEqual(got, append([]any{}, want...)) || s["valid"] != (len(want) == 0) {
			d.Fatalf("it is %v, valid %v; want %v", got, s["valid"], want)
		}
		return s
	}
	s := why("network-down", "network-failed")
	if at := s["networks"].(object); at["mgmt"].(object)["phase"] != "up" || at["compute"].(object)["reason"] != "ended" ||
		at["compute"].(object)["error"] == nil {
		d.Error("the networks are", at)
	}
	d.refused("POST", "/v0/networks/fault", `{"network": "compute", "kind": "manager-crash", "on": true}`, 409, "network-down")
	if err := os.Remove(d.ends); err != nil {
		d.Fatal(err)
	}
	d.startAgain("compute")
	s = why("network-failed")
	accept := func(seq any) object {
		return d.does("POST", "/v0/accept", fmt.Sprintf(`{"run": %q, "seq": %v}`, s["run"], seq))
	}
	if a := accept(0); a["valid"] != false {
		d.Error("a failure is accepted that the driver had not seen")
	}
	if a := accept(s["seq"]); a["valid"] != true {
		d.Error("it is not valid after it is accepted:", a)
	}
	if s := why(); !reflect.DeepEqual(s["whyBefore"], []any{"network-failed"}) {
		d.Error("what was accepted is", s["whyBefore"])
	}
}
