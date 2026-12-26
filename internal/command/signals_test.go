// SPDX-License-Identifier: Apache-2.0

package command

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sineferro/flightpath/internal/standin"
)

// started is flightpath as a process of its own, whose end is on over.
func started(t *testing.T, stdout io.Writer, args ...string) (cmd *exec.Cmd, over chan syscall.WaitStatus) {
	t.Helper()
	cmd = exec.Command(os.Args[0], args...)
	cmd.Env, cmd.Stdout, cmd.Stderr = append(os.Environ(), asMain+"=1"), stdout, t.Output()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	over = make(chan syscall.WaitStatus, 1)
	go func() {
		cmd.Wait()
		over <- cmd.ProcessState.Sys().(syscall.WaitStatus)
	}()
	t.Cleanup(func() { cmd.Process.Kill() })
	return cmd, over
}

// A command that works out a figure or a plan does not look at its context, so the first signal ends it, by the signal itself.
func TestTheFirstSignalEndsWhatOnlyWorks(t *testing.T) {
	for _, sent := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run("report "+sent.String(), func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "net.yaml")
			if err := syscall.Mkfifo(file, 0o600); err != nil {
				t.Fatal(err)
			}
			cmd, over := started(t, nil, "report", file)
			w, err := os.OpenFile(file, os.O_WRONLY, 0) // which is there once the command reads
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			cmd.Process.Signal(sent)
			if got := standin.Wait(t, "its end", over); !got.Signaled() || got.Signal() != sent {
				t.Errorf("it ended with %d, signal %v", got.ExitStatus(), got.Signal())
			}
		})
		t.Run("make "+sent.String(), func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			cmd, over := started(t, w, "make", "net", "--hosts", "1024", "--rails", "8") // its file is larger than a pipe takes
			w.Close()
			if _, err := io.ReadFull(r, make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
			cmd.Process.Signal(sent)
			if got := standin.Wait(t, "its end", over); !got.Signaled() || got.Signal() != sent {
				t.Errorf("it ended with %d, signal %v", got.ExitStatus(), got.Signal())
			}
		})
	}
}

// deaf is a pipe that nobody reads any more.
func deaf(t *testing.T) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	t.Cleanup(func() { w.Close() })
	return w
}

// A network serves on where the reader of its log or of its line has gone.
func TestItServesOnWithoutAReader(t *testing.T) {
	d := drive(t, true)
	d.start()()
	d.log = deaf(t) // the next run says there that it goes on from the last
	d.start()
	if code, _ := d.send("GET", "/v0/status", ""); code != http.StatusOK {
		t.Error("the status is", code)
	}
	d.end(syscall.SIGTERM)

	joined := &until{text: "joined", seen: make(chan struct{})}
	d.args = append(d.args, "--remote", "%h/eth0", "--remote-listen", "127.0.0.1:0")
	d.log = joined
	d.start()
	cmd, over := started(t, deaf(t), "ethernet-ports", "--to", d.at["mgmt"].Listen,
		"--sockets", "host-1/eth0="+filepath.Join(newCards(t).dir, "1"))
	standin.Wait(t, "its port is joined", joined.seen)
	cmd.Process.Signal(syscall.SIGTERM)
	if got := standin.Wait(t, "its end", over); got.Signaled() || got.ExitStatus() != 0 {
		t.Errorf("it ended with %d, signal %v", got.ExitStatus(), got.Signal())
	}
}
