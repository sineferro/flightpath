// SPDX-License-Identifier: Apache-2.0

package command

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/program"
)

// The API is at a socket that is this user's alone, and the next run takes the place of one that was killed.
func TestServeAtASocket(t *testing.T) {
	d := drive(t, true)
	path := filepath.Join(filepath.Dir(d.args[2]), "api")
	d.args = append(d.args, "--listen", "unix:"+path)
	d.start()
	if is, err := os.Stat(path); err != nil || is.Mode() != fs.ModeSocket|0o600 {
		t.Fatal(is, err)
	}
	if d.api != "http://socket" || d.status()["valid"] != true {
		t.Error("it is at", d.api, d.status())
	}
	var stderr strings.Builder
	args := append([]string{}, d.args...)
	args[2] = t.TempDir()
	if code := run(standin.Context(t), args, &stderr, &stderr); code != program.Usage ||
		!strings.Contains(stderr.String(), "another process has the socket "+path+": stop it") {
		t.Errorf("a second one ended with %d, %s", code, &stderr)
	}
	d.end(syscall.SIGKILL)
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("a killed one leaves its socket:", err)
	}
	d.start()()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Error("at its end the socket is there:", err)
	}
}

func TestListenAPI(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		address string
		plain   bool
		says    string
	}{
		{"unix:here", true, "the whole path"},
		{"unix:", true, "the whole path"},
		{"unix:" + dir + "/s", false, "takes no --cert"},
		{"unix:" + dir + "/no/s", true, dir + "/no/s"},
		{"unix:" + file, true, file + " is there, and is no socket"},
		{"0.0.0.0:0", true, "--listen: without a certificate it is IP:PORT of a loopback address"},
		{"192.0.2.1:0", true, "--listen: without a certificate it is IP:PORT of a loopback address"},
		{"here", false, `--listen: "here" is not IP:PORT, as 127.0.0.1:8440 is`},
		{"localhost:8440", true, `"localhost:8440" is not IP:PORT`},
		{":8443", false, `":8443" is not IP:PORT`},
		{"127.0.0.1:99999", true, "is not IP:PORT"},
		{"", true, `"" is not IP:PORT`},
	} {
		_, _, err := listenAPI(t.Context(), c.address, c.plain)
		if program.CodeOf(err) != program.Usage || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %q", c.address, err, c.says)
		}
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "mine" {
		t.Errorf("the file has %q, %v", b, err)
	}
	for _, address := range []string{"unix:" + dir + "/s", "127.0.0.1:0", "[::1]:0"} {
		l, at, err := listenAPI(t.Context(), address, true)
		if err != nil {
			if address == "[::1]:0" {
				continue // a computer may have no IPv6
			}
			t.Fatal(address, err)
		}
		if _, _, err := listenAPI(t.Context(), at, true); program.CodeOf(err) != program.Usage {
			t.Errorf("another has %s too: %v", at, err)
		}
		if got := l.Addr().String(); got != strings.TrimPrefix(at, "unix:") {
			t.Errorf("%s is at %s, and picked was %s", address, got, at)
		}
		if _, is := l.(*net.UnixListener); is != strings.HasPrefix(address, "unix:") {
			t.Errorf("%s is a %T", address, l)
		}
		l.Close()
	}
}
