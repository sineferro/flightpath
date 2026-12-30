// SPDX-License-Identifier: Apache-2.0

package ufm

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

const (
	token = "bm9ib2R5OnRoaXMtaXMtYS1zdGFuZC1pbg=="
	keys  = 2 // of a port
)

// adapters is a fabric with three ports, and the site whose power its manager has.
type adapters struct {
	mu    sync.Mutex
	dark  bool
	asked func(context.Context) error // as someone asks for the ports, nil for nothing
	gone  error                       // of the manager
}

var cabled = []infiniband.Port{
	{End: fabric.End{Enclosure: "tray-1", Port: "hca0"}, GUID: 0x11, System: 0x10, LID: 1, State: "Active", LinkUp: true},
	{End: fabric.End{Enclosure: "tray-1", Port: "hca1"}, GUID: 0x21, System: 0x20, State: "Initialize", LinkUp: true},
	{End: fabric.End{Enclosure: "tray-2", Port: "hca0"}, GUID: 0x0200000000000031, System: 0x0200000000000030, LID: 49151,
		State: "Down"},
}

func (a *adapters) Ports(ctx context.Context) ([]infiniband.Port, error) {
	if a.asked != nil {
		return cabled, a.asked(ctx)
	}
	return cabled, nil
}

func (a *adapters) Managed() error { return a.gone }

func (a *adapters) State() (fabric.State, <-chan struct{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return fabric.State{Enclosures: map[string]fabric.Enclosure{"tray-1": {Powered: !a.dark}, "tray-2": {}}}, nil
}

func (a *adapters) lose() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.dark = true
}

type trial struct {
	*Server
	t       testing.TB
	fabric  *adapters
	path    string // of the partitions
	handler http.Handler
	log     *strings.Builder
}

func newTrial(t testing.TB) *trial {
	a, log := new(adapters), new(strings.Builder)
	known := func(guid partition.GUID) bool { return guid == 0x11 || guid == 0x21 || guid == 0x0200000000000031 }
	logger := slog.New(slog.NewTextHandler(log, nil))
	path := filepath.Join(t.TempDir(), "p.json")
	s, err := partition.OpenSubnet(path, "infiniband/tray-1/hca0", known, keys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	server := &Server{Site: a, Manager: "tray-1", Fabric: a, Partitions: s, Token: token, Version: "1.2.3", Log: logger}
	return &trial{Server: server, t: t, fabric: a, path: path, handler: server.handler(), log: log}
}

// file is the partitions as the disk has them.
func (tr *trial) file() string {
	tr.t.Helper()
	b, err := os.ReadFile(tr.path)
	if err != nil {
		tr.t.Fatal(err)
	}
	return string(b)
}

// breakDisk has the disk take no change.
func (tr *trial) breakDisk() {
	tr.t.Helper()
	if err := errors.Join(os.Remove(tr.path), os.Mkdir(tr.path, 0o700)); err != nil {
		tr.t.Fatal(err)
	}
}

func request(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, "/ufmRestV3/"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Basic "+token)
	return r
}

func (tr *trial) do(method, path, body string) (int, string) {
	w := httptest.NewRecorder()
	tr.handler.ServeHTTP(w, request(method, path, body))
	return w.Code, w.Body.String()
}

// did is a request that is done, and gives its answer.
func (tr *trial) did(method, path, body string) string {
	tr.t.Helper()
	code, answer := tr.do(method, path, body)
	if code != http.StatusOK {
		tr.t.Fatalf("%s %s %s: %d %s", method, path, body, code, answer)
	}
	return answer
}

const (
	bind   = "resources/pkeys"
	unbind = "actions/remove_guids_from_pkey"
	setQoS = "resources/pkeys/qos_conf"

	guidsOf = "?guids_data=true"
	qosOf   = "?qos_conf=true"
	bothOf  = "?guids_data=true&qos_conf=true"

	// What the client sends, with every member that it has.
	first = `{"pkey":"0x5","ip_over_ib":true,"membership":"full","index0":true,"guids":["0000000000000011"]}`

	limitedOne = `{"guid":"0000000000000021","index0":false,"membership":"limited"}`
	management = `{"partition":"management","ip_over_ib":true,"guids":[],"membership":"full"}`
)

// The answers are compared whole: the client takes a body for that of a partition which is not there by its two bytes.
func TestReads(t *testing.T) {
	tr := newTrial(t)
	tr.did("POST", bind, first)
	tr.did("POST", bind, `{"pkey":"0x7ffe","ip_over_ib":false,"membership":"limited","index0":false,"guids":["0x21"]}`)
	tr.did("PUT", setQoS, `{"pkey":"0x7ffe","mtu_limit":4,"rate_limit":200.0,"service_level":3}`)
	for path, want := range map[string]string{
		"app/ufm_version": `{"ufm_release_version":"1.2.3"}`,
		"app/smconf": `{"subnet_prefix":"0xfe80000000000000","m_key":"0x0000000000000000","sm_key":"0x0000000000000001",` +
			`"sa_key":"0x0000000000000001","m_key_per_port":false}`,
		"resources/ports?sys_type=Computer": `[{"guid":"0000000000000011","name":"0000000000000011_1",` +
			`"systemID":"0000000000000010","lid":1,"dname":"hca0","system_name":"tray-1","physical_state":"Link Up",` +
			`"logical_state":"Active"},{"guid":"0000000000000021","name":"0000000000000021_1","systemID":"0000000000000020",` +
			`"lid":0,"dname":"hca1","system_name":"tray-1","physical_state":"Link Up","logical_state":"Initialize"},` +
			`{"guid":"0200000000000031","name":"0200000000000031_1","systemID":"0200000000000030","lid":49151,"dname":"hca0",` +
			`"system_name":"tray-2","physical_state":"Link Down","logical_state":"Down"}]`,
		bind + qosOf: `{"0x5":{"partition":"api_pkey_0x5","ip_over_ib":true,` +
			`"qos_conf":{"mtu_limit":2,"service_level":0,"rate_limit":2.5}},` +
			`"0x7ffe":{"partition":"api_pkey_0x7ffe","ip_over_ib":false,` +
			`"qos_conf":{"mtu_limit":4,"service_level":3,"rate_limit":200}},` +
			`"0x7fff":{"partition":"management","ip_over_ib":true,` +
			`"qos_conf":{"mtu_limit":2,"service_level":0,"rate_limit":2.5}}}`,
		bind + guidsOf: `{"0x5":{"partition":"api_pkey_0x5","ip_over_ib":true,` +
			`"guids":[{"guid":"0000000000000011","index0":true,"membership":"full"}]},` +
			`"0x7ffe":{"partition":"api_pkey_0x7ffe","ip_over_ib":false,"guids":[` + limitedOne + `]},` +
			`"0x7fff":` + management + `}`,
		bind + "/0x5": `{"partition":"api_pkey_0x5","ip_over_ib":true}`,
		bind + "/5?guids_data=false&qos_conf=false": `{"partition":"api_pkey_0x5","ip_over_ib":true}`,
		bind + "/0x7ffe" + bothOf: `{"partition":"api_pkey_0x7ffe","ip_over_ib":false,` +
			`"qos_conf":{"mtu_limit":4,"service_level":3,"rate_limit":200},"guids":[` + limitedOne + `]}`,
		bind + "/0x7fff" + guidsOf: management,
		bind + "/0x7fff":           `{"partition":"management","ip_over_ib":true}`,
		bind + "/0x6" + bothOf:     `{}`,
		bind + "/0x0":              `{}`,
	} {
		if got := tr.did("GET", path, ""); got != want {
			t.Errorf("%s gives\n%s\nwant\n%s", path, got, want)
		}
	}
	w := httptest.NewRecorder()
	if tr.handler.ServeHTTP(w, request("GET", bind, "")); w.Header().Get("Content-Type") != "application/json" {
		t.Error(w.Header())
	}
}

func TestChanges(t *testing.T) {
	const second = `{"pkey":"0x5","ip_over_ib":false,"membership":"limited","index0":false,` +
		`"guids":["0x21","0200000000000031"]}`
	const wide = `{"pkey":"0x5","mtu_limit":4,"rate_limit":2.5,"service_level":15}`
	const only = `{"guid":"0000000000000011","index0":true,"membership":"full"}`
	partition := func(ipoib bool, qos, guids string) string {
		return fmt.Sprintf(`{"partition":"api_pkey_0x5","ip_over_ib":%t,"qos_conf":%s,"guids":[%s]}`, ipoib, qos, guids)
	}
	const byDefault = `{"mtu_limit":2,"service_level":0,"rate_limit":2.5}`
	const asSet = `{"mtu_limit":4,"service_level":15,"rate_limit":2.5}`
	const others = `,{"guid":"0000000000000021","index0":false,"membership":"limited"},` +
		`{"guid":"0200000000000031","index0":false,"membership":"limited"}`
	for _, c := range []struct {
		name string
		do   [][3]string
		want string // of the partition 5
	}{
		{"one is made", [][3]string{{"POST", bind, first}}, partition(true, byDefault, only)},
		{"one is extended", [][3]string{{"POST", bind, first}, {"POST", bind, second}}, partition(false, byDefault, only+others)},
		{"a member becomes another", [][3]string{{"POST", bind, second}, {"POST", bind, first},
			{"POST", unbind, `{"pkey":"5","guids":["0000000000000021"]}`}}, partition(true, byDefault,
			only+`,{"guid":"0200000000000031","index0":false,"membership":"limited"}`)},
		{"a QoS stays", [][3]string{{"POST", bind, first}, {"PUT", setQoS, wide}, {"POST", bind, second}},
			partition(false, asSet, only+others)},
		{"a QoS goes with the partition", [][3]string{{"POST", bind, first}, {"PUT", setQoS, wide},
			{"POST", unbind, `{"pkey":"0x5","guids":["0x11"]}`}, {"POST", bind, first}}, partition(true, byDefault, only)},
		{"the last member goes", [][3]string{{"POST", bind, first},
			{"POST", unbind, `{"pkey":"0x5","guids":["0x11","0x99"]}`}}, `{}`},
		{"none is removed from", [][3]string{{"POST", unbind, `{"pkey":"0x5","guids":["0x11"]}`}}, `{}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTrial(t)
			for _, do := range c.do {
				if got := tr.did(do[0], do[1], do[2]); got != "{}" {
					t.Errorf("%s gives %q", do[2], got)
				}
				if tr.file() != string(tr.Partitions.Save()) {
					t.Errorf("%s is answered before the disk has it", do[2])
				}
			}
			if got := tr.did("GET", bind+"/0x5"+bothOf, ""); got != c.want {
				t.Errorf("there is\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// bodies is what is refused for its body, and with what.
var bodies = []struct {
	path, body string
	code       int
}{
	{bind, ``, 400},
	{bind, `null`, 400},
	{bind, `[]`, 400},
	{bind, first + `x`, 400},
	{bind, `{"ip_over_ib":true,"membership":"full","index0":true,"guids":["0x11"]}`, 400},
	{bind, `{"pkey":"0x5","membership":"full","index0":true,"guids":["0x11"]}`, 400},
	{bind, `{"pkey":"0x5","ip_over_ib":true,"index0":true,"guids":["0x11"]}`, 400},
	{bind, `{"pkey":"0x5","ip_over_ib":true,"membership":"full","guids":["0x11"]}`, 400},
	{bind, `{"pkey":"0x5","ip_over_ib":true,"membership":"full","index0":true}`, 400},
	{bind, strings.Replace(first, `{`, `{"partition":"x",`, 1), 400},
	{bind, strings.Replace(first, "0x5", "0x7fff", 1), 400},
	{bind, strings.Replace(first, "0x5", "0x8005", 1), 400},
	{bind, strings.Replace(first, "0x5", "0x0", 1), 400},
	{bind, strings.Replace(first, "0x5", "five", 1), 400},
	{bind, strings.Replace(first, "0x5", "a", 1), 400},
	{bind, strings.Replace(first, `"0000000000000011"`, ``, 1), 400}, // and there is no such partition
	{bind, strings.Replace(first, "0x5", "0x1_0", 1), 400},
	{bind, strings.Replace(first, `"0x5"`, `5`, 1), 400},
	{bind, strings.Replace(first, "full", "both", 1), 400},
	{bind, strings.Replace(first, "0000000000000011", "x", 1), 400},
	{bind, strings.Replace(first, "0000000000000011", "10000000000000011", 1), 400},
	{bind, strings.Replace(first, `"0000000000000011"`, `"0x11","0x12"`, 1), 404},
	{bind, strings.Replace(first, "0000000000000011", "0000000000000000", 1), 404},
	{bind, strings.Replace(first, "0000000000000011", "0x21", 1), 409}, // it is in two
	{unbind, `{"guids":["0x21"]}`, 400},
	{unbind, `{"pkey":"0x1"}`, 400},
	{unbind, `{"pkey":"0x1","guids":["x"]}`, 400},
	{unbind, `{"pkey":"0x7fff","guids":["0x21"]}`, 400},
	{unbind, `{"pkey":"0x1","guids":["0x21"],"force":true}`, 400},
	{setQoS, `{"mtu_limit":2,"rate_limit":10,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x1","rate_limit":10,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":2,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":2,"rate_limit":10}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":3,"rate_limit":10,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":2,"rate_limit":15,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":2,"rate_limit":400,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":2,"rate_limit":10,"service_level":16}`, 400},
	{setQoS, `{"pkey":"0x1","mtu_limit":2,"rate_limit":10,"service_level":-1}`, 400},
	{setQoS, `{"pkey":"0x7fff","mtu_limit":2,"rate_limit":10,"service_level":0}`, 400},
	{setQoS, `{"pkey":"0x5","mtu_limit":2,"rate_limit":10,"service_level":0}`, 404},
}

func method(path string) string {
	if path == setQoS {
		return "PUT"
	}
	return "POST"
}

// taken is a trial with a port that has room for no other partition.
func taken(t testing.TB) *trial {
	tr := newTrial(t)
	for _, key := range []string{"0x1", "0x2"} {
		tr.did("POST", bind, strings.NewReplacer("0x5", key, "0000000000000011", "0x21").Replace(first))
	}
	return tr
}

func TestRefusals(t *testing.T) {
	tr := taken(t)
	was := tr.file()
	refused := func(what string, code, want int, answer string) {
		t.Helper()
		var why struct{ Error string }
		if err := json.Unmarshal([]byte(answer), &why); code != want || err != nil || why.Error == "" {
			t.Errorf("%s gives %d %s; want %d", what, code, answer, want)
		}
		if tr.file() != was {
			t.Fatalf("%s is refused, and changed the partitions to\n%s", what, tr.file())
		}
	}
	for _, c := range bodies {
		code, answer := tr.do(method(c.path), c.path, c.body)
		refused(c.path+" "+c.body, code, c.code, answer)
	}
	long := strings.Replace(first, `"0000000000000011"`, `"0x11"`+strings.Repeat(`,"0x11"`, maxBody/7), 1)
	code, answer := tr.do("POST", bind, long)
	refused("a body without end", code, http.StatusRequestEntityTooLarge, answer)

	for _, c := range []struct {
		method, path string
		code         int
	}{
		{"GET", "", 404},
		{"GET", "app", 404},
		{"GET", "app/tokens", 404},
		{"GET", "/app/ufm_version", 404},
		{"GET", "app/../app/ufm_version", 404},
		{"POST", "resources//pkeys", 404},
		{"GET", "resources/systems", 404},
		{"GET", "resources/pkeys/", 404},
		{"GET", "resources/pkeys/0x1/x", 404},
		{"GET", unbind, 404},
		{"GET", setQoS, 400},
		{"HEAD", "app/ufm_version", 404},
		{"POST", "app/ufm_version", 404},
		{"PUT", bind, 404},
		{"DELETE", bind + "/0x1", 404},
		{"POST", setQoS, 404},
		{"PUT", unbind, 404},
		{"GET", bind + "/0x8001", 400},
		{"GET", bind + "/x", 400},
		{"GET", bind + "?guids_data=1", 400},
		{"GET", bind + "?qos_conf", 400},
		{"GET", bind + "?qos_conf=true&qos_conf=false", 400},
		{"GET", bind + "?page=2", 400},
		{"GET", bind + "?%zz", 400},
		{"GET", bind + "/0x1?page=2", 400},
		{"GET", "resources/ports?sys_type=Switch", 400},
		{"GET", "resources/ports?active=true", 400},
		{"GET", "app/smconf?x=1", 400},
		{"POST", bind + "?x=1", 400},
	} {
		code, answer := tr.do(c.method, c.path, first)
		refused(c.method+" "+c.path, code, c.code, answer)
	}
}

func TestCredentials(t *testing.T) {
	tr := newTrial(t)
	for _, header := range []string{"", token, "Bearer " + token, "Basic", "Basic x", "Basic " + token + "x", "basic " + token} {
		for _, path := range []string{"app/ufm_version", "nothing"} {
			r, w := request("GET", path, ""), httptest.NewRecorder()
			r.Header.Set("Authorization", header)
			if tr.handler.ServeHTTP(w, r); w.Code != http.StatusUnauthorized || w.Header().Get("WWW-Authenticate") == "" {
				t.Errorf("%s with %q gives %d", path, header, w.Code)
			}
		}
	}
	if said := tr.log.String(); said != "" {
		t.Errorf("it logged %q", said)
	}
}

func TestNothingIsMadeUp(t *testing.T) {
	tr := newTrial(t)
	tr.did("POST", bind, first)
	was := tr.did("GET", bind+bothOf, "")
	tr.breakDisk()
	tr.fabric.asked = func(context.Context) error { return errors.New("no answer") }
	for _, do := range [][3]string{
		{"GET", "resources/ports", ""},
		{"POST", bind, strings.Replace(first, "0x5", "0x6", 1)},
		{"POST", unbind, `{"pkey":"0x5","guids":["0x11"]}`},
		{"PUT", setQoS, `{"pkey":"0x5","mtu_limit":4,"rate_limit":10,"service_level":0}`},
	} {
		if code, answer := tr.do(do[0], do[1], do[2]); code != http.StatusServiceUnavailable {
			t.Errorf("%s %s gives %d %s", do[0], do[1], code, answer)
		}
	}
	if got := tr.did("GET", bind+bothOf, ""); got != was {
		t.Errorf("the partitions became\n%s", got)
	}
}

func TestNothingChangesWithoutTheManager(t *testing.T) {
	tr := newTrial(t)
	tr.did("POST", bind, first)
	was := tr.file()
	tr.fabric.gone = infiniband.ErrManager
	for _, do := range [][3]string{
		{"POST", bind, strings.Replace(first, "0x5", "0x6", 1)},
		{"POST", unbind, `{"pkey":"0x5","guids":["0x11"]}`},
		{"PUT", setQoS, `{"pkey":"0x5","mtu_limit":4,"rate_limit":10,"service_level":0}`},
	} {
		code, answer := tr.do(do[0], do[1], do[2])
		if code != http.StatusServiceUnavailable || !strings.Contains(answer, "the subnet manager is not running") {
			t.Errorf("%s gives %d %s", do[1], code, answer)
		}
	}
	if tr.file() != was {
		t.Errorf("the partitions became\n%s", tr.file())
	}
	tr.did("GET", bind, "")
	tr.did("GET", "resources/ports", "")
}

// A P_Key without 0x is decimal, in a body and in a path.
func TestADecimalKey(t *testing.T) {
	tr := newTrial(t)
	tr.did("POST", bind, strings.Replace(first, "0x5", "10", 1))
	want := tr.did("GET", bind+"/0xa", "")
	if got := tr.did("GET", bind+"/10", ""); got != want || !strings.Contains(got, "api_pkey_0xa") {
		t.Errorf("10 is %s, and 0xa %s", got, want)
	}
}

// aborts says whether a call breaks its connection instead of an answer.
func (tr *trial) aborts(method, path, body string) (aborted bool) {
	defer func() { aborted = recover() == http.ErrAbortHandler }()
	code, answer := tr.do(method, path, body)
	tr.t.Errorf("%s %s gives %d %s", method, path, code, answer)
	return false
}

// Such a call would else be answered with 200, and the client takes no more than that for a change that is done.
func TestNoAnswerAfterTheEnd(t *testing.T) {
	tr := newTrial(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	defer func() {
		if err := recover(); err != http.ErrAbortHandler || w.Body.Len() > 0 {
			t.Errorf("%v, and the answer is %d %s", err, w.Code, w.Body)
		}
	}()
	tr.handler.ServeHTTP(w, request("POST", bind, first).WithContext(ctx))
}

func TestRates(t *testing.T) {
	tr := newTrial(t)
	tr.did("POST", bind, first)
	for _, rate := range []string{"2.5", "5", "10", "14", "20", "25", "30", "40", "56", "60", "80", "100", "112", "120", "168",
		"200", "300"} {
		tr.did("PUT", setQoS, `{"pkey":"0x5","mtu_limit":2,"rate_limit":`+rate+`,"service_level":0}`)
		if got := tr.did("GET", bind+"/0x5"+qosOf, ""); !strings.Contains(got, `"rate_limit":`+rate+`}`) {
			t.Errorf("after %s it is %s", rate, got)
		}
	}
}

func TestNoAnswerWithoutPower(t *testing.T) {
	tr := newTrial(t)
	tr.fabric.asked = func(context.Context) error { tr.fabric.lose(); return nil }
	if !tr.aborts("GET", "resources/ports", "") {
		t.Error("it is not aborted as the power goes")
	}
	was := tr.file()
	if !tr.aborts("POST", bind, first) || tr.file() != was {
		t.Error("a change is done without power")
	}
}

// deadlines notes when the body has to be there.
type deadlines struct {
	*httptest.ResponseRecorder
	set []time.Time
}

func (d *deadlines) SetReadDeadline(t time.Time) error {
	d.set = append(d.set, t)
	return nil
}

// A change may wait long for the site, so the limit is of the body alone.
func TestLimits(t *testing.T) {
	tr := newTrial(t)
	w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	tr.handler.ServeHTTP(w, request("POST", bind, first))
	if len(w.set) != 2 || w.set[0].IsZero() || !w.set[1].IsZero() {
		t.Errorf("the body's limits are %v", w.set)
	}
}

func (tr *trial) serve(ctx context.Context) (address string, over chan error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		tr.t.Fatal(err)
	}
	over = make(chan error, 1)
	go func() { over <- tr.Serve(ctx, l) }()
	return l.Addr().String(), over
}

func TestServe(t *testing.T) {
	withTLS := httptest.NewUnstartedServer(nil)
	withTLS.StartTLS()
	defer withTLS.Close()
	for scheme, certificates := range map[string][]tls.Certificate{"http": nil, "https": withTLS.TLS.Certificates} {
		t.Run(scheme, func(t *testing.T) {
			tr := newTrial(t)
			tr.Certificates = certificates
			ctx, cancel := context.WithCancel(t.Context())
			address, over := tr.serve(ctx)
			begun, ended := make(chan struct{}), false
			tr.fabric.asked = func(ctx context.Context) error {
				close(begun)
				<-ctx.Done()
				for { // it outlives the listener
					c, err := net.Dial("tcp", address)
					if err != nil {
						break
					}
					c.Close()
				}
				ended = true
				return ctx.Err()
			}
			client := withTLS.Client()
			defer client.CloseIdleConnections()
			get := func(path string) (string, error) {
				r, err := http.NewRequest("GET", scheme+"://"+address+"/ufmRestV3/"+path, nil)
				if err != nil {
					t.Fatal(err)
				}
				r.Header.Set("Authorization", "Basic "+token)
				res, err := client.Do(r)
				if err != nil {
					return "", err
				}
				defer res.Body.Close()
				b, err := io.ReadAll(res.Body)
				return string(b), err
			}
			// Net/http would answer this by itself.
			r := &http.Request{Method: "OPTIONS", URL: &url.URL{Scheme: scheme, Host: address, Opaque: "*"}}
			if res, err := client.Do(r); err != nil || res.StatusCode != http.StatusUnauthorized {
				t.Error("OPTIONS * without a token:", res, err)
			} else {
				res.Body.Close()
			}
			if got, err := get("app/ufm_version"); err != nil || got != `{"ufm_release_version":"1.2.3"}` {
				t.Error(got, err)
			}
			answered := make(chan struct{})
			go func() {
				got, err := get("resources/ports")
				if err == nil && strings.HasPrefix(got, "[") {
					t.Errorf("a call that has not ended is answered with %s", got)
				}
				close(answered)
			}()
			await.Within(t, begun, "the call")
			cancel()
			if err := await.Within(t, over, "its end"); err != nil || !ended {
				t.Errorf("%v, and the call is over: %t", err, ended)
			}
			await.Within(t, answered, "the end of the call")
			if _, err := get("app/ufm_version"); err == nil {
				t.Error("it answers after the end")
			}
		})
	}
}

// A client that says nothing, or begins and does not go on, holds up no end.
func TestServeEndsWithSilentClients(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	address, over := newTrial(t).serve(ctx)
	for _, says := range []string{"", "POST /ufmRestV3/resources/pkeys HTTP/1.1\r\nHost: x\r\nContent-Length: 9\r\n" +
		"Authorization: Basic " + token + "\r\nExpect: 100-continue\r\n\r\n"} {
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if io.WriteString(c, says); says != "" {
			c.Read(make([]byte, 1)) // it waits for the body
		}
	}
	cancel()
	if err := await.Within(t, over, "its end"); err != nil {
		t.Error(err)
	}
}

// It ends the API, whose error it is.
func TestAPanicInACall(t *testing.T) {
	tr := newTrial(t)
	tr.fabric.asked = func(context.Context) error { panic("what it was") }
	address, over := tr.serve(standin.Context(t))
	r := request("GET", "resources/ports", "")
	r.RequestURI, r.URL.Scheme, r.URL.Host = "", "http", address
	if answer, err := http.DefaultClient.Do(r); err == nil {
		answer.Body.Close()
		t.Error("it is answered with", answer.Status)
	}
	if err := await.Within(t, over, "its end"); !errors.Is(err, held.ErrPanic) {
		t.Error("it ended with", err)
	}
}

func TestServeEndsWithItsListener(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan error)
	go func() { over <- newTrial(t).Serve(t.Context(), l) }()
	c, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(standin.Limit))
	io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	from := bufio.NewReader(c)
	res, err := http.ReadResponse(from, nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	l.Close()
	if err := await.Within(t, over, "its end"); !errors.Is(err, net.ErrClosed) {
		t.Error(err)
	}
	if _, err := from.ReadByte(); err != io.EOF && !errors.Is(err, syscall.ECONNRESET) {
		t.Errorf("a connection outlives it: %v", err)
	}
}

// Whatever a body has, it is done and seen, or refused and nothing changed.
func FuzzBodies(f *testing.F) {
	for _, c := range bodies {
		f.Add(c.path == bind, c.path == setQoS, c.body)
	}
	f.Add(true, false, first)
	f.Add(false, false, `{"pkey":"0x1","guids":["0x21"]}`)
	f.Add(false, true, `{"pkey":"0x1","mtu_limit":4,"rate_limit":200.0,"service_level":3}`)
	f.Fuzz(func(t *testing.T, binds, sets bool, body string) {
		tr, path := taken(t), unbind
		if binds {
			path = bind
		} else if sets {
			path = setQoS
		}
		was := tr.file()
		code, answer := tr.do(method(path), path, body)
		if done := code == http.StatusOK; done != (answer == "{}") || !done && tr.file() != was {
			t.Fatalf("%d %s, and the partitions are\n%s", code, answer, tr.file())
		}
		if code >= 500 {
			t.Fatalf("%d %s", code, answer)
		}
		var all map[string]struct {
			QoS struct {
				MTU  int     `json:"mtu_limit"`
				Rate float64 `json:"rate_limit"`
			} `json:"qos_conf"`
			GUIDs []struct{ GUID string }
		}
		if err := json.Unmarshal([]byte(tr.did("GET", bind+bothOf, "")), &all); err != nil {
			t.Fatal(err)
		}
		for key, p := range all {
			if p.QoS.MTU != 2 && p.QoS.MTU != 4 || p.QoS.Rate < 2.5 {
				t.Errorf("%s has %+v", key, p.QoS)
			}
			for _, m := range p.GUIDs {
				if m.GUID != "0000000000000011" && m.GUID != "0000000000000021" && m.GUID != "0200000000000031" {
					t.Errorf("%s has the member %s", key, m.GUID)
				}
			}
		}
	})
}
