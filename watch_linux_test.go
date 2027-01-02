// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/api/ended"
	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/internal/standin"
)

// The test binary is flightpath, and its watcher, where it is not go test that started it.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-test.") {
		main()
	}
	os.Exit(m.Run())
}

// An ibsim writes down its environment and then has flightpath crash, which is told.
func TestACrashIsToldAndNoChildHasTheSwitches(t *testing.T) {
	got := make(chan ended.Ended, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e ended.Ended
		if r.URL.Path == "/v0/ended" && json.UnmarshalRead(r.Body, &e) == nil {
			select {
			case got <- e:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	dir := isolate.SocketDir(t)
	env, ibsim := filepath.Join(dir, "env"), filepath.Join(dir, "ibsim")
	script := "#!/bin/sh\nenv > '" + env + "'\nkill -QUIT $PPID\nexec tail -f /dev/null\n"
	if err := os.WriteFile(ibsim, []byte(script), 0o700); err != nil { //nolint:gosec // it is to be run
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "infiniband", "examples/networks/rails.yaml", "--dir",
		filepath.Join(dir, "run"), "--ibsim", ibsim, "--umad2sim", os.DevNull, "--opensm", "/bin/true")
	cmd.Env = append(os.Environ(), "FLIGHTPATH_TELL="+server.URL+"/v0/ended", "FLIGHTPATH_TELL_TOKEN=a-token-of-a-test",
		"FLIGHTPATH_SENTRY_DSN="+strings.Replace(server.URL, "//", "//key@", 1)+"/7", "FLIGHTPATH_SENTRY_ENVIRONMENT=test")
	if out, err := cmd.CombinedOutput(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 2 {
		t.Fatalf("flightpath did not crash: %v: %s", err, out)
	}
	deadline, cancel := context.WithTimeout(t.Context(), standin.Limit)
	defer cancel()
	select {
	case e := <-got:
		if e.Program != "flightpath" || e.Reason != "crashed" || !strings.HasPrefix(e.Stack, "SIGQUIT") {
			t.Errorf("told %s %s: %s", e.Program, e.Reason, e.Error)
		}
	case <-deadline.Done():
		t.Fatal("nothing was told")
	}
	text, err := os.ReadFile(env)
	if err != nil || !strings.Contains(string(text), "PATH=") {
		t.Fatal("the child wrote no environment", err)
	}
	for _, name := range []string{"FLIGHTPATH_TELL", "FLIGHTPATH_SENTRY"} {
		if strings.Contains(string(text), name) {
			t.Errorf("the child has a %s switch", name)
		}
	}
}

// FLIGHTPATH_PROFILES=yes serves Go's profiles to the operator, and without it there is no such page.
func TestProfilesAreServedOnlyWithTheSwitch(t *testing.T) {
	dir := isolate.SocketDir(t)
	file := filepath.Join(dir, "net.yaml")
	network := "apiVersion: flightpath/v0\nkind: Network\ntechnology: Ethernet 25\nlanes: 1\nadapters: [{plane: 1}]\n" +
		"hosts: {\"host-{1..3}\": {}}\nswitches: {net-leaf-1: {level: 1, plane: 1, ports: 4}}\n" +
		"cables: [{a: \"host-{1..3}/eth0\", b: \"net-leaf-1/swp{1..3}\"}]\n"
	if err := os.WriteFile(file, []byte(network), 0o600); err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]int{"": http.StatusNotFound, "yes": http.StatusOK} {
		run := filepath.Join(dir, "run"+value)
		cmd := exec.CommandContext(t.Context(), os.Args[0], "ethernet", file, "--dir", run)
		cmd.Env = append(os.Environ(), "FLIGHTPATH_PROFILES="+value)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var ready endpoint.Ready
		if err := json.UnmarshalDecode(jsontext.NewDecoder(stdout), &ready); err != nil {
			t.Fatal("never ready: ", err)
		}
		token, err := os.ReadFile(filepath.Join(run, "token"))
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, ready.API+"/debug/pprof/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("FLIGHTPATH_PROFILES=%q: %d, want %d", value, res.StatusCode, want)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}
}
