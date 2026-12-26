// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The program that a release ships passes the check that its build makes: its modules are listed, and it reports its version.
// One with a tag, with cgo or of another version does not, nor does one that links a module which nobody listed.
func TestReleaseBinary(t *testing.T) {
	const version = "v0.0.0-0a1b2c3"
	build := func(cgo string, args ...string) string {
		file := filepath.Join(t.TempDir(), "flightpath")
		cmd := exec.CommandContext(t.Context(), "go", append(append([]string{"build", "-trimpath", "-ldflags",
			"-X github.com/sineferro/flightpath/program.stamped=" + version, "-o", file}, args...), ".")...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED="+cgo, "GOFLAGS=", "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return file
	}
	check := func(file, want string) (string, error) {
		out, err := exec.CommandContext(t.Context(), "scripts/check-release-binary.sh", file, want).CombinedOutput()
		return string(out), err
	}
	released := build("0")
	if out, err := check(released, version); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	// The tests of internal/ufm link a module that no program does.
	unlisted := filepath.Join(t.TempDir(), "unlisted")
	cmd := exec.CommandContext(t.Context(), "go", "test", "-c", "-trimpath", "-o", unlisted, "./internal/ufm")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, c := range []struct{ name, file, version, says string }{
		{"another version", released, "v0.0.0-3c2b1a0", "does not hold the version"},
		{"a tag", build("0", "-tags", "extra"), version, "built with the tags extra"},
		{"cgo", build("1"), version, "built with cgo"},
		{"a module that is not listed", unlisted, version, "github.com/santhosh-tekuri/jsonschema/v6"},
	} {
		if out, err := check(c.file, c.version); err == nil || !strings.Contains(out, c.says) {
			t.Errorf("%s: %v, %q", c.name, err, out)
		}
	}
}
