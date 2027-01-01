// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/flightpath/internal/standin"
)

// OpenSM has files of its own for some of its engines, and one that is killed leaves what it was at. The end of the test holds
// them to what --fresh erases.
func TestInfinibandFilesOfEngines(t *testing.T) {
	programs, saquery := ibPrograms(t), os.Getenv("FLIGHTPATH_SAQUERY")
	if saquery == "" {
		t.Skip("FLIGHTPATH_SAQUERY names no program to run")
	}
	for _, engine := range []string{"updn", "ftree", "lash", "dfsssp"} {
		d := one(t, "infiniband", "ib", threeHosts("ib", "NDR", 4), "--ibsim", programs["IBSIM"], "--opensm", programs["OPENSM"],
			"--umad2sim", programs["UMAD2SIM"], "--routes", "--qos", "--saquery", saquery, "--routing-engine", engine)
		d.start()
		routes := filepath.Join(d.args[3], "ib", "routes", "saquery.txt")
		for limit := time.Now().Add(standin.Limit); ; time.Sleep(time.Millisecond) {
			if _, err := os.Stat(routes); err == nil {
				break
			} else if time.Now().After(limit) {
				t.Fatal(engine, err)
			}
		}
		d.end(syscall.SIGKILL)
	}
}

// The same on ibsim and OpenSM themselves, as iblinkinfo sees it.
func TestServeOnRealPrograms(t *testing.T) {
	var programs []string
	for _, name := range []string{"IBSIM", "UMAD2SIM", "OPENSM", "IBLINKINFO"} {
		path := os.Getenv("FLIGHTPATH_" + name)
		if path == "" {
			t.Skip("FLIGHTPATH_IBSIM, _UMAD2SIM, _OPENSM and _IBLINKINFO name no programs to run")
		}
		programs = append(programs, path)
	}
	file := networkFile(t, "compute.yaml", threeHosts("compute", "NDR", 4))
	d := &driven{T: t, args: []string{"serve", "--dir", filepath.Join(t.TempDir(), "run"), file,
		"--ibsim", programs[0], "--umad2sim", programs[1], "--opensm", programs[2]}}
	d.start()
	env, in := os.Environ(), t.TempDir()
	compute := d.status()["networks"].(object)["compute"].(object)
	for name, value := range compute["infiniband"].(object)["environment"].(object) {
		env = append(env, fmt.Sprint(name, "=", value))
	}
	see := func() string {
		cmd := exec.CommandContext(standin.Context(t), programs[3], "-l")
		cmd.Dir, cmd.Env = in, env
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range linkLine.FindAllStringSubmatch(string(out), -1) {
			if l[1] == "compute-leaf-1" && l[3] == "2" {
				return l[4]
			}
		}
		return ""
	}
	// Whether a link is there is so once an act is answered. That it is active is for OpenSM to do.
	now := func(state string) {
		t.Helper()
		if got := see(); !strings.Contains(got, state) {
			t.Errorf("the port is %q, want %s", got, state)
		}
	}
	active := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), standin.Limit)
		defer cancel()
		for !strings.Contains(see(), "Active") {
			select {
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
				t.Fatal("OpenSM does not make the link active")
			}
		}
	}
	name, _ := json.Marshal(filepath.Join(in, "snapshot"))
	active()
	d.act("path", `{"path": "host-2/hca0", "out": true}`)
	now("Down")
	d.does("POST", "/v0/snapshot", fmt.Sprintf(`{"file": %s}`, name))
	d.act("fault", `{"network": "compute", "kind": "manager-crash", "on": true}`)
	d.act("path", `{"path": "host-2/hca0", "out": false}`)
	now("Initialize")
	d.act("fault", `{"network": "compute", "kind": "manager-crash", "on": false}`)
	active()
	d.does("POST", "/v0/restore", fmt.Sprintf(`{"file": %s}`, name))
	now("Down")
}
