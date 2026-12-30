// SPDX-License-Identifier: Apache-2.0

package gpuid

import (
	"context"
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
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

func reader(file string) *Reader {
	return New(File(file), regexp.MustCompile(`^GPU_(\d+)$`), slog.New(slog.DiscardHandler))
}

func TestAsk(t *testing.T) {
	bmc := standin.NewBMC(t, "tray", map[string]string{"GPU_0": standin.GPU("0xfedcba9876543210"), "GPU_1": standin.GPU("1f"),
		"GPU_2": "", "GPU_3": standin.GPU("none"), "GPU_4": standin.GPU("0"), "CPU_5": standin.GPU("5"),
		"GPU_6": standin.GPU("0X2A")})
	r := reader(bmc.File)
	want := map[string]uint64{"0": 0xfedcba9876543210, "1": 0x1f, "6": 0x2a}
	if got, err := r.ask(t.Context(), "tray"); !reflect.DeepEqual(got, want) || err != nil {
		t.Fatalf("%v, not %v: %v", got, want, err)
	}
	bmc.Set("/redfish/v1/Systems/s/Processors/GPU_1", "")
	delete(want, "1")
	if got, err := r.ask(t.Context(), "tray"); !reflect.DeepEqual(got, want) || !errors.Is(err, errRead) {
		t.Errorf("%v, not %v: %v", got, want, err)
	}
	for _, name := range []string{"other", "nobody"} {
		if got, err := r.ask(t.Context(), name); got != nil || err == nil {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestARefusedLoginIsTold(t *testing.T) {
	for status, want := range map[int]error{http.StatusUnauthorized: errLogin, http.StatusForbidden: errLogin,
		http.StatusNotFound: errRead} {
		bmc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		if _, err := reader(fileOf(t, bmc.Listener.Addr().String())).ask(t.Context(), "tray"); !errors.Is(err, want) {
			t.Errorf("%d gives %v, want %v", status, err, want)
		}
		bmc.Close()
	}
}

func fileOf(t *testing.T, address string) string {
	path := filepath.Join(t.TempDir(), "bmcs")
	text := fmt.Sprintf(`[{"name":"tray","bmcs":[{"redfish":%q,"user":"u","password":"p"}]}]`, address)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheLoginGoesToTheBMCAlone(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("another host was asked for %s", r.URL)
	}))
	defer other.Close()
	elsewhere := other.Listener.Addr().String()
	var asked []string
	bmc := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/redfish/v1/Systems":
			fmt.Fprintf(w, `{"Members":[{"@odata.id":"@%s/a"},{"@odata.id":"//%[1]s/b"},{"@odata.id":"https://%[1]s/c"},
				{"@odata.id":"d"},{"@odata.id":"/moved"}]}`, elsewhere)
		case "/moved":
			http.Redirect(w, r, other.URL+"/e", http.StatusTemporaryRedirect)
		}
	}))
	closed := make(chan struct{}, 9)
	bmc.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			closed <- struct{}{}
		}
	}
	bmc.StartTLS()
	defer bmc.Close()
	if _, err := reader(fileOf(t, bmc.Listener.Addr().String())).ask(t.Context(), "tray"); !errors.Is(err, errRead) {
		t.Error(err)
	}
	<-closed // it keeps no connection after a read
	if want := []string{"/redfish/v1/Systems", "/moved"}; !slices.Equal(asked, want) {
		t.Errorf("the BMC was asked for %q, not %q", asked, want)
	}
}

// A login is in what is asked of the BMC, and neither in the error of a read nor in the log.
func TestTheLoginIsNotSaid(t *testing.T) {
	bmc := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer bmc.Close()
	path := filepath.Join(t.TempDir(), "bmcs")
	for _, at := range []string{bmc.Listener.Addr().String(), "127.0.0.1:1", "%zz"} {
		text := fmt.Sprintf(`[{"name":"tray","bmcs":[{"redfish":%q,"user":"the-user","password":"the-password"}]}]`, at)
		for _, text := range []string{text, text + "]"} {
			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			said := make(logged, 1)
			r := reader(path)
			r.log = slog.New(slog.NewTextHandler(said, nil))
			ctx, cancel := context.WithCancel(t.Context())
			over := make(chan struct{})
			go func() { defer close(over); r.readAll(ctx, "tray", fabric.Run{}, []string{"0"}) }()
			line := await.Within(t, said, "a line of the log")
			cancel()
			<-over
			_, err := r.ask(t.Context(), "tray")
			if err == nil {
				t.Fatalf("%s: it was read", at)
			}
			for _, secret := range []string{"the-user", "the-password", "dGhlLXVzZXI6"} { // the last is of the header
				if strings.Contains(err.Error()+line, secret) {
					t.Errorf("%s: the login is in %q or %q", at, err, line)
				}
			}
		}
	}
}

// logged has the first line of a log.
type logged chan string

func (l logged) Write(b []byte) (int, error) {
	select {
	case l <- string(b):
	default:
	}
	return len(b), nil
}

// A file that somebody is still writing is not one without the enclosure, and nothing of it is said.
func TestAFileThatIsBroken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bmcs")
	const whole = `[{"name":"tray","bmcs":[{"redfish":"h:1","user":"u","password":"secret"}]}`
	for text, want := range map[string]error{whole + "]": nil, whole + ",]": errFile, whole: errFile, "": errFile, "{}": errFile,
		"[]": ErrNoBMC, `[{"name":"tray"}]`: ErrNoBMC} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := File(path)("tray"); !errors.Is(err, want) || err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: %v, want %v", text, err, want)
		}
	}
}

func TestAnAnswerHasALimit(t *testing.T) {
	bmc := standin.NewBMC(t, "tray", map[string]string{"GPU_0": standin.GPU("10")})
	r := reader(bmc.File)
	for size, want := range map[int]error{maxAnswer / 2: nil, maxAnswer: errRead} {
		bmc.Set("/redfish/v1/Systems",
			`{"More":"`+strings.Repeat("x", size)+`","Members":[{"@odata.id":"/redfish/v1/Systems/s"}]}`)
		if got, err := r.ask(t.Context(), "tray"); err != want || (len(got) == 1) != (want == nil) {
			t.Errorf("%d bytes more: %v, %v", size, got, err)
		}
	}
}

// Two answers in one, or a part of another, are of a BMC that is broken.
func TestAnAnswerWithMoreAfterItsEnd(t *testing.T) {
	bmc := standin.NewBMC(t, "tray", map[string]string{"GPU_0": standin.GPU("10")})
	const systems = `{"Members":[{"@odata.id":"/redfish/v1/Systems/s"}]}`
	for after, want := range map[string]error{"\n \n": nil, systems: errRead, "}": errRead, "<html>": errRead} {
		bmc.Set("/redfish/v1/Systems", systems+after)
		if got, err := reader(bmc.File).ask(t.Context(), "tray"); err != want || (len(got) == 1) != (want == nil) {
			t.Errorf("with %q after it: %v, %v", after, got, err)
		}
	}
}

type slow func(*http.Request) (*http.Response, error)

func (s slow) RoundTrip(r *http.Request) (*http.Response, error) { return s(r) }

// Each answer is in time, and all of them are not.
func TestAReadHasALimit(t *testing.T) {
	path := fileOf(t, "bmc")
	synctest.Test(t, func(t *testing.T) {
		r := reader(path)
		r.http.Transport = slow(func(req *http.Request) (*http.Response, error) {
			select {
			case <-time.After(answerLimit - time.Second):
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			body := `{"Members":[` + strings.Repeat(`{"@odata.id":"/s"},`, 1000) + `{"@odata.id":"/s"}]}`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		began := time.Now()
		if _, err := r.ask(t.Context(), "tray"); !errors.Is(err, errRead) || time.Since(began) != time.Minute {
			t.Errorf("it read for %v: %v", time.Since(began), err)
		}
	})
}

// A BMC that makes up GPUs, others at each read, has no more kept for it.
func TestOnlyTheGPUsThatAreThereAreKept(t *testing.T) {
	r := reader("")
	names := []string{"0", "1"}
	r.keep("tray", fabric.Run{}, map[string]uint64{"0": 1, "77": 2}, names)
	if r.keep("tray", fabric.Run{}, map[string]uint64{"78": 3}, names) {
		t.Error("GPU 1 has no id, and nothing is missing")
	}
	if got, want := r.Of("tray", fabric.Run{}), map[string]uint64{"0": 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v, not %v", got, want)
	}
	if !r.keep("tray", fabric.Run{}, map[string]uint64{"1": 4}, names) {
		t.Error("each GPU has an id, and one is missing")
	}
}

func FuzzAt(f *testing.F) {
	for _, id := range []string{"/redfish/v1/Systems/a?b=c", "//h/a", "@h/a", "https://h/a", "/@h", "///h/a", "//@", ""} {
		f.Add(id)
	}
	f.Fuzz(func(t *testing.T, id string) {
		at, err := BMC{Redfish: "127.0.0.1:1"}.at(id)
		if err != nil {
			return
		}
		u, err := url.Parse(at)
		if err != nil || u.Scheme != "https" || u.Host != "127.0.0.1:1" || u.User != nil || !strings.HasPrefix(id, "/") {
			t.Fatalf("%q leads to %q: %v", id, at, err)
		}
	})
}

// tray is a site of one compute node with two GPUs, and its BMC, in a test's own time.
type tray struct {
	began time.Time

	mu       sync.Mutex
	run      fabric.Run
	changed  chan struct{}
	hangs    bool
	bodies   map[string]string
	reads    []time.Duration // when each read of it began
	underWay int
}

func (s *tray) State() (fabric.State, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fabric.State{Enclosures: map[string]fabric.Enclosure{"tray": {Run: s.run}}}, s.changed
}

func (s *tray) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.URL.Path == "/redfish/v1/Systems" {
		s.reads = append(s.reads, time.Since(s.began))
	}
	s.underWay++
	defer func() { s.underWay-- }()
	if s.underWay > 1 {
		return nil, errors.New("two at a time")
	}
	if s.hangs {
		s.mu.Unlock()
		<-r.Context().Done()
		time.Sleep(time.Millisecond) // the end of a request takes its time
		s.mu.Lock()
		return nil, r.Context().Err()
	}
	body, ok := s.bodies[r.URL.Path]
	if !ok {
		return nil, errors.New("no answer")
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func (s *tray) set(do func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	do()
	close(s.changed)
	s.changed = make(chan struct{})
}

// since gives the reads that began after an instant, from there, and forgets all.
func (s *tray) since(at time.Time) []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	reads := s.reads
	s.reads = nil
	for i := range reads {
		reads[i] -= at.Sub(s.began)
	}
	return reads
}

// follow runs Follow in a bubble while do runs.
func follow(t *testing.T, do func(t *testing.T, s *tray, r *Reader)) {
	path := fileOf(t, "bmc")
	synctest.Test(t, func(t *testing.T) {
		s := &tray{began: time.Now(), changed: make(chan struct{}), bodies: map[string]string{}}
		r := reader(path)
		r.http.Transport = s
		ctx, cancel := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() {
			defer close(over)
			r.Follow(ctx, s, func(fabric.State) map[string][]string { return map[string][]string{"tray": {"0", "1"}} })
		}()
		synctest.Wait()
		do(t, s, r)
		cancel()
		await.Within(t, over, "its end")
	})
}

const seconds = time.Second

func TestAReadIsTriedAgainUntilAllIsThere(t *testing.T) {
	follow(t, func(t *testing.T, s *tray, r *Reader) {
		time.Sleep(36 * seconds)
		pauses := []time.Duration{0, 1 * seconds, 3 * seconds, 7 * seconds, 15 * seconds, 25 * seconds, 35 * seconds}
		if got := s.since(s.began); !slices.Equal(got, pauses) {
			t.Errorf("it read at %v, not %v", got, pauses)
		}
		first, second := fabric.Run{}, fabric.Run{Life: 1}
		const processors = "/redfish/v1/Systems/s/Processors"
		again := time.Now()
		s.set(func() {
			s.run = second
			s.bodies["/redfish/v1/Systems"] = `{"Members":[{"@odata.id":"/redfish/v1/Systems/s"}]}`
			s.bodies["/redfish/v1/Systems/s"] = `{"Processors":{"@odata.id":"` + processors + `"}}`
			s.bodies[processors] = `{"Members":[{"@odata.id":"/0"},{"@odata.id":"/1"}]}`
			s.bodies["/0"] = `{"Id":"GPU_0"` + standin.GPU("10") + `}`
			s.bodies["/1"] = `{"Id":"GPU_1"}`
		})
		synctest.Wait()
		partly := map[string]uint64{"0": 0x10}
		early := r.Of("tray", second)
		if !reflect.DeepEqual(early, partly) || r.Of("tray", first) != nil {
			t.Errorf("%v, and %v of the run before", early, r.Of("tray", first))
		}
		s.set(func() {
			delete(s.bodies, "/0")
			s.bodies["/1"] = `{"Id":"GPU_1"` + standin.GPU("11") + `}`
		})
		time.Sleep(time.Hour)
		if got, want := r.Of("tray", second), map[string]uint64{"0": 0x10, "1": 0x11}; !reflect.DeepEqual(got, want) {
			t.Errorf("%v, not %v", got, want)
		}
		if !reflect.DeepEqual(early, partly) {
			t.Error("what was given has changed")
		}
		if got := s.since(again); !slices.Equal(got, []time.Duration{0, seconds}) {
			t.Errorf("it read at %v of the second run", got)
		}
	})
}

func TestOtherHardwareInTheSameLifeIsReadAgain(t *testing.T) {
	follow(t, func(t *testing.T, s *tray, r *Reader) {
		has := func(id string) {
			s.bodies["/redfish/v1/Systems"] = `{"Members":[{"@odata.id":"/s"}]}`
			s.bodies["/s"] = `{"Processors":{"@odata.id":"/p"}}`
			s.bodies["/p"] = `{"Members":[{"@odata.id":"/0"},{"@odata.id":"/1"}]}`
			s.bodies["/0"], s.bodies["/1"] = `{"Id":"GPU_0"`+standin.GPU(id)+`}`, `{"Id":"GPU_1"`+standin.GPU("2")+`}`
		}
		s.set(func() { s.run.Life = 1; has("1") })
		synctest.Wait()
		s.set(func() { s.run.Hardware++; has("3") })
		synctest.Wait()
		want := map[string]uint64{"0": 3, "1": 2}
		if got := r.Of("tray", fabric.Run{Life: 1, Hardware: 1}); !reflect.DeepEqual(got, want) {
			t.Errorf("%v, not %v", got, want)
		}
	})
}

func TestABMCThatHangs(t *testing.T) {
	follow(t, func(t *testing.T, s *tray, r *Reader) {
		s.set(func() { s.run.Life, s.hangs = 1, true })
		synctest.Wait()
		s.since(s.began)
		began := time.Now()
		if got := r.Of("tray", fabric.Run{Life: 1}); got != nil || time.Now() != began {
			t.Errorf("%v after %v", got, time.Since(began))
		}
		time.Sleep(answerLimit + firstPause + time.Second) // into the second read
		s.set(func() { s.run.Life = 2 })
		time.Sleep(time.Second)
		ms := time.Millisecond
		if got, want := s.since(began), []time.Duration{answerLimit + firstPause + ms, 7*seconds + ms}; !slices.Equal(got, want) {
			t.Errorf("it read at %v, not %v", got, want)
		}
	})
}
