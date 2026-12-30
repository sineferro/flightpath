// SPDX-License-Identifier: Apache-2.0

package ib

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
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

// cabled is two trays at a leaf. The second one's cable may be out, and the first tray, which has OpenSM, without power.
func cabled(in, power bool) fabric.State {
	end := func(text string) fabric.End {
		enclosure, port, _ := strings.Cut(text, "/")
		return fabric.End{Enclosure: enclosure, Port: port}
	}
	return fabric.State{Links: []fabric.Link{{A: end("tray-1/hca0"), B: end("leaf/p1"), Up: power},
		{A: end("tray-2/hca0"), B: end("leaf/p2"), Up: in}},
		Enclosures: map[string]fabric.Enclosure{"tray-1": {Powered: power}, "tray-2": {Powered: true}, "leaf": {Powered: true}}}
}

type lab struct {
	*testing.T
	net  *Network
	src  *source
	ends string // has ibsim end at the next link that goes, once it is there
}

func config(t *testing.T) (c Config, ends string) {
	ibsim, opensm := standin.Programs(t)
	return Config{Ibsim: ibsim, OpenSM: opensm, Umad2sim: os.DevNull, Dir: t.TempDir(), Speed: "NDR",
		UFM: &UFM{Address: isolate.Loopback(), Token: "a-token", Version: "1.2.3"}}, filepath.Join(filepath.Dir(ibsim), "ends")
}

func newLab(t *testing.T) *lab {
	t.Helper()
	c, ends := config(t)
	l := &lab{T: t, src: &source{Board: fabric.NewBoard(cabled(true, true))}, ends: ends}
	var err error
	if l.net, err = Open(t.Context(), network.Site{Source: l.src}, c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.net.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	l.start()
	return l
}

func (l *lab) until(want network.Phase) network.Status {
	l.Helper()
	for {
		s, changed := l.net.Status()
		if s.Phase == want {
			return s
		}
		if s.Phase == network.Failed {
			l.Fatal(s.Err)
		}
		await.Within(l, changed, "it is "+string(want))
	}
}

func (l *lab) start() {
	l.Helper()
	for err := l.net.Start(); err != nil; err = l.net.Start() {
		if err != network.ErrEnding {
			l.Fatal(err)
		}
	}
	l.until(network.Up)
}

func (l *lab) fails() error {
	l.Helper()
	for {
		s, changed := l.net.Status()
		if s.Phase == network.Failed {
			return s.Err
		}
		await.Within(l, changed, "it fails")
	}
}

// asks gives the status of an answer of UFM's API, or an error where nobody listens.
func (l *lab) asks() (int, error) {
	l.Helper()
	r, err := http.NewRequestWithContext(standin.Context(l), http.MethodGet,
		"http://"+l.net.UFM()+"/ufmRestV3/app/ufm_version", nil)
	if err != nil {
		l.Fatal(err)
	}
	r.Header.Set("Authorization", "Basic a-token")
	r.Close = true
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		return 0, err
	}
	answer.Body.Close()
	return answer.StatusCode, nil
}

func (l *lab) listens(want bool) {
	l.Helper()
	for end := standin.Context(l); end.Err() == nil; {
		_, err := l.asks()
		// a server that closes drops its calls just before it leaves its port
		if want && err == nil || !want && errors.Is(err, syscall.ECONNREFUSED) {
			return
		}
	}
	l.Fatalf("it does not come to listen %t", want)
}

func member(l *lab) partition.Keyed {
	l.Helper()
	ports, err := l.net.e.fabric.Ports(standin.Context(l))
	if err != nil || len(ports) != 2 {
		l.Fatal(ports, err)
	}
	return partition.Keyed{Key: 7, Name: "seven", Members: []partition.Member{{GUID: ports[1].GUID, Full: true}}}
}

func (l *lab) has(want int) {
	l.Helper()
	if all, _ := l.net.e.partitions.All(); len(all) != want {
		l.Errorf("it has %v, want %d", all, want)
	}
}

func TestAnIbsimThatEnds(t *testing.T) {
	l := newLab(t)
	if err := l.net.e.partitions.Add(t.Context(), member(l)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.ends, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l.src.Set(cabled(false, true))
	if err := l.fails(); !strings.Contains(err.Error(), "exit status 3") {
		t.Error(err)
	}
	// What it owns is there while it is down, and a change is taken.
	l.has(1)
	saved := l.net.Save()
	if err := l.net.e.partitions.Remove(t.Context(), 7, []partition.GUID{member0(t, saved)}); err != nil {
		t.Fatal(err)
	}
	l.has(0)
	if err := l.net.Restore(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	l.has(1)
	if err := l.net.Settle(t.Context()); err != network.ErrDown {
		t.Error("it is down, and settles with", err)
	}
	if err := os.Remove(l.ends); err != nil {
		t.Fatal(err)
	}
	l.start()
	l.has(1)
}

func member0(t *testing.T, saved []byte) (g partition.GUID) {
	t.Helper()
	found := regexp.MustCompile(`"guid": "([0-9a-f:]+)"`).FindSubmatch(saved)
	if found == nil || g.UnmarshalText(found[1]) != nil {
		t.Fatalf("no member is in %s", saved)
	}
	return g
}

// A panic in a call of the API's ends the network, and not the program.
func TestAPanicInACall(t *testing.T) {
	l := newLab(t)
	if status, err := l.asks(); status != http.StatusOK || err != nil {
		t.Fatal(status, err)
	}
	l.src.bad.Store(true)
	if _, err := l.asks(); err == nil {
		t.Error("it answers")
	}
	if err := l.fails(); !errors.Is(err, network.ErrPanic) {
		t.Error(err)
	}
	l.src.bad.Store(false)
	l.start()
	if status, err := l.asks(); status != http.StatusOK || err != nil {
		t.Error(status, err)
	}
}

func TestTheAPIGoesDown(t *testing.T) {
	l := newLab(t)
	fault := fabric.Fault{Kind: fabric.APIDown}
	for range 2 {
		if err := l.net.Fail(t.Context(), fault); err != nil {
			t.Fatal(err)
		}
		l.listens(false)
		if s, _ := l.net.Status(); s.Phase != network.Up || len(s.Faults) != 1 || s.Faults[0] != fault {
			t.Errorf("%+v", s)
		}
	}
	if err := l.net.Mend(t.Context(), fault); err != nil {
		t.Fatal(err)
	}
	l.listens(true)
	if s, _ := l.net.Status(); len(s.Faults) > 0 {
		t.Error(s.Faults)
	}
	l.src.Set(cabled(true, false))
	l.listens(false)
	if err := l.net.Fail(t.Context(), fault); err != fabric.ErrNoAPI {
		t.Error("without power it says", err)
	}
	taken, err := net.Listen("tcp", l.net.UFM())
	if err != nil {
		t.Fatal(err)
	}
	l.src.Set(cabled(true, true))
	if err := l.fails(); !errors.Is(err, syscall.EADDRINUSE) {
		t.Error(err)
	}
	taken.Close()
	l.start()
	l.listens(true)
}

// With new power, or in another run, somebody has started it again.
func TestAnAPIThatIsDownEndsWithThePowerAndTheRun(t *testing.T) {
	l := newLab(t)
	for _, again := range []func(){
		func() {
			l.src.Set(cabled(true, false))
			for {
				s, changed := l.net.Status()
				if len(s.Faults) == 0 {
					break
				}
				await.Within(t, changed, "the end of the fault")
			}
			l.src.Set(cabled(true, true))
		},
		func() {
			if err := l.net.Stop(standin.Context(t)); err != nil {
				t.Fatal(err)
			}
			l.start()
		},
	} {
		if err := l.net.Fail(t.Context(), fabric.Fault{Kind: fabric.APIDown}); err != nil {
			t.Fatal(err)
		}
		l.listens(false)
		again()
		l.listens(true)
		if s, _ := l.net.Status(); len(s.Faults) > 0 {
			t.Error(s.Faults)
		}
	}
}

func TestAManagerThatCrashes(t *testing.T) {
	l := newLab(t)
	fault := fabric.Fault{Kind: fabric.ManagerCrash}
	if err := l.net.Fail(t.Context(), fault); err != nil {
		t.Fatal(err)
	}
	if s, _ := l.net.Status(); len(s.Faults) != 1 || s.Faults[0] != fault || s.Trouble != nil {
		t.Errorf("%+v", s)
	}
	if err := l.net.e.fabric.Managed(); err == nil {
		t.Error("it is managed")
	}
	if err := l.net.Mend(t.Context(), fault); err != nil {
		t.Fatal(err)
	}
	if s, _ := l.net.Status(); len(s.Faults) != 0 {
		t.Errorf("%+v", s)
	}
}

func TestWhatOpenRefuses(t *testing.T) {
	good, _ := config(t)
	site := network.Site{Source: fabric.NewBoard(cabled(true, true))}
	for text, change := range map[string]func(*Config){
		"of a loopback address": func(c *Config) { c.UFM = &UFM{Address: "0.0.0.0:0", Token: "x"} },
		"needs a token":         func(c *Config) { c.UFM = &UFM{Address: "127.0.0.1:0"} },
		"no cable ends at":      func(c *Config) { c.Manager.Port = "hca9" },
	} {
		c := good
		change(&c)
		if _, err := Open(t.Context(), site, c); err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%v, want %q", err, text)
		}
	}
	good.UFM = nil
	n, err := Open(t.Context(), site, good)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close(t.Context())
	if err := n.e.Fail(t.Context(), fabric.Fault{Kind: fabric.APIDown}); err != fabric.ErrNoAPI {
		t.Error(err)
	}
	if _, err := Open(t.Context(), site, good); err == nil || !strings.Contains(err.Error(), "has the directory") {
		t.Error("two have one directory:", err)
	}
}

func TestTheGUIDsOfCards(t *testing.T) {
	c, _ := config(t)
	site := network.Site{Source: fabric.NewBoard(cabled(true, true))}
	const given = "02:a5:00:00:00:00:71:01"
	for _, ports := range [][]DataPort{nil, {{At: fabric.End{Enclosure: "tray-2", Port: "hca0"}}},
		{{fabric.End{Enclosure: "tray-2", Port: "hca0"}, given}}} {
		if c.Dir = t.TempDir(); ports != nil {
			c.Data = Data{Listen: "127.0.0.1:0", Ports: ports}
		}
		n, err := Open(t.Context(), site, c)
		if err != nil {
			t.Fatal(err)
		}
		defer n.Close(t.Context())
		switch all := n.GUIDs(); {
		case ports == nil && all != nil:
			t.Error("without cards there are", all)
		case ports != nil && (len(all) != 1 || !regexp.MustCompile(`^02(:[0-9a-f]{2}){7}$`).MatchString(all["tray-2/hca0"]) ||
			(all["tray-2/hca0"] == given) != (ports[0].GUID == given)):
			t.Error("the cards are", all)
		}
	}
}

func TestLimitsOfCables(t *testing.T) {
	l := newLab(t)
	if _, err := l.net.Period(t.Context()); err != fabric.ErrNoLimit {
		t.Error("without one the period is", err)
	}
	c, _ := config(t)
	c.Data = Data{"127.0.0.1:0", []DataPort{{At: fabric.End{Enclosure: "tray-2", Port: "hca0"}}},
		Limits{1_000_000, map[fabric.End]int64{{Enclosure: "leaf", Port: "p1"}: 2_000_000}}}
	n, err := Open(t.Context(), network.Site{Source: fabric.NewBoard(cabled(true, true))}, c)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close(t.Context())
	if got := n.e.fabric.Limits; !reflect.DeepEqual(got, infiniband.Limits(c.Data.Limits)) {
		t.Errorf("the limits are %v", got)
	}
	if _, err := n.Period(t.Context()); err != network.ErrDown {
		t.Error("it is down, and its period is", err)
	}
	c.Dir, c.QoS = t.TempDir(), true
	if _, err := Open(t.Context(), network.Site{Source: fabric.NewBoard(cabled(true, true))}, c); err == nil {
		t.Error("there are lanes with a limit")
	}
	c.Dir, c.QoS, c.Data.Limits.Of = t.TempDir(), false, map[fabric.End]int64{{Enclosure: "leaf", Port: "p9"}: 2_000_000}
	if _, err := Open(t.Context(), network.Site{Source: fabric.NewBoard(cabled(true, true))}, c); err == nil {
		t.Error("there is a limit without a cable")
	}
}

func TestAManagerThatEndsByItself(t *testing.T) {
	l := newLab(t)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(l.ends), "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	for _, trouble := range []bool{true, false} { // and then it is started again
		for {
			s, changed := l.net.Status()
			if (s.Trouble != nil) == trouble {
				break
			}
			await.Within(t, changed, fmt.Sprintf("trouble %t", trouble))
		}
	}
}
