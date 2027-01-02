// SPDX-License-Identifier: Apache-2.0

package command

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/process/group"
	"github.com/sineferro/libhootl/qemu/qemutest"

	"github.com/sineferro/flightpath/internal/standin"
)

// The test binary is flightpath where this is set, so that a test can start and signal the real thing.
const asMain = "FLIGHTPATH_TEST_AS_MAIN"

func TestMain(m *testing.M) {
	group.Reaper()
	// It is also qemu-img and a QEMU, by other names, and also to a flightpath that it started.
	if filepath.Base(os.Args[0]) == "qemu-img" {
		os.Exit(playImg(os.Args[1:]))
	}
	qemutest.Main(func(f *qemutest.Fake, _ json.RawMessage) qemutest.Player { return plain{f} })
	if os.Getenv(asMain) != "" {
		os.Exit(Main(""))
	}
	// The guides name their files from the root.
	if err := os.Chdir("../.."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// launch runs flightpath until the test ends or a signal of its choice does, and reads the line that it prints once it is ready.
func launch(t *testing.T, log io.Writer, ready any, args ...string) (pid int, end func(syscall.Signal)) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), asMain+"=1")
	cmd.Stderr = log
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	end = func(by syscall.Signal) {
		once.Do(func() {
			defer time.AfterFunc(standin.Limit, func() { cmd.Process.Kill() }).Stop()
			cmd.Process.Signal(by)
			if err := cmd.Wait(); err != nil && by != syscall.SIGKILL {
				t.Errorf("%v ended with %v", args, err)
			}
		})
	}
	t.Cleanup(func() { end(syscall.SIGTERM) })
	defer time.AfterFunc(standin.Limit, func() { cmd.Process.Kill() }).Stop()
	if err := json.NewDecoder(stdout).Decode(ready); err != nil {
		t.Fatalf("%v was never ready: %v", args, err)
	}
	return cmd.Process.Pid, end
}
