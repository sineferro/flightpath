// SPDX-License-Identifier: Apache-2.0

package device

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/sineferro/libhootl/qemu/child"
)

// Tools are what this computer has for devices.
type Tools struct {
	QEMU, Img   string
	Accelerator string // for -machine accel=, the best first
	NoKVM       error  // why Linux on a computer of the guests' kind runs them without KVM, which is 10 or more times slower
	Nested      bool   // KVM lets a guest have guests
	Code, Vars  string // of QEMU's own UEFI, "" where it has none
	Memory      int64  // of this computer in bytes, 0 where it is not known, as outside Linux
	Free        int64  // of that, what is free to take, likewise
}

// Find looks for QEMU, by a name in PATH or a path, "" for qemu-system-x86_64, and for what goes with it. Nothing is started.
func Find(qemu string) (Tools, error) { return find(qemu, runtime.GOOS, runtime.GOARCH, "/") }

// find is Find on a computer of goos and goarch whose /dev and /sys are below root.
func find(qemu, goos, goarch, root string) (Tools, error) {
	qemu = cmp.Or(qemu, "qemu-system-x86_64")
	path, err := exec.LookPath(qemu)
	if err != nil {
		return Tools{}, fmt.Errorf("there is no QEMU: %w", err)
	}
	t := Tools{QEMU: path, Accelerator: child.Accelerators(goos, goarch, "amd64")}
	t.Memory, t.Free = memory(filepath.Join(root, "proc/meminfo"))
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Tools{}, err
	}
	// qemu-img of the same QEMU reads the same formats.
	if t.Img, err = exec.LookPath(filepath.Join(filepath.Dir(real), "qemu-img")); err != nil {
		if t.Img, err = exec.LookPath("qemu-img"); err != nil {
			return Tools{}, fmt.Errorf("there is no qemu-img beside %s or in PATH", path)
		}
	}
	share := filepath.Join(filepath.Dir(real), "..", "share", "qemu")
	code, vars := filepath.Join(share, "edk2-x86_64-code.fd"), filepath.Join(share, "edk2-i386-vars.fd")
	if image("", code, "") == nil && image("", vars, "") == nil {
		t.Code, t.Vars = code, vars // the variables of both kinds of PC have one name
	}
	if !strings.HasPrefix(t.Accelerator, "kvm") {
		return t, nil
	}
	kvm, err := os.OpenFile(filepath.Join(root, "dev/kvm"), os.O_RDWR, 0)
	if err != nil {
		t.Accelerator, t.NoKVM = "tcg", err
		return t, nil
	}
	kvm.Close() //nolint:errcheck // nothing was written
	for _, module := range []string{"kvm_intel", "kvm_amd"} {
		t.Nested = t.Nested || yes(filepath.Join(root, "sys/module", module, "parameters/nested"))
	}
	return t, nil
}

// memory is MemTotal of meminfo.
func memory(path string) (total, free int64) {
	f, err := os.Open(path) //nolint:gosec // /proc/meminfo
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	for lines := bufio.NewScanner(io.LimitReader(f, 64<<10)); lines.Scan(); {
		fields := strings.Fields(lines.Text())
		if len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		kb, err := strconv.ParseInt(fields[1], 10, 48)
		switch {
		case err != nil:
		case fields[0] == "MemTotal:":
			total = kb << 10
		case fields[0] == "MemAvailable:":
			free = kb << 10
		}
	}
	return total, free
}

func yes(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 2))
	return err == nil && (bytes.HasPrefix(b, []byte("Y")) || bytes.HasPrefix(b, []byte("1")))
}

// Can says why a device cannot run with these tools, or nil.
func (t Tools) Can(f File) error {
	switch {
	case f.Firmware == "uefi" && t.Code == "":
		return errors.New("firmware: uefi: this QEMU has no UEFI of its own: give the path of an image")
	case f.Nested && !t.Nested:
		return errors.New("nested: it needs KVM that lets a guest have guests")
	}
	return nil
}
