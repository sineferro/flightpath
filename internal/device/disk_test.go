// SPDX-License-Identifier: Apache-2.0

package device

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheDiskOfADevice(t *testing.T) {
	b := newBench(t)
	image := b.c.Machines[0].File.Disk.Image
	dir := filepath.Join(b.c.Dir, "leaf")
	disk, vars := filepath.Join(dir, diskName), filepath.Join(dir, varsName)
	b.c.Machines[0].File.Firmware = "uefi"
	open := func() error {
		s, err := New(t.Context(), b.c)
		if err == nil {
			err = s.Close()
		}
		return err
	}
	read := func(path string) string {
		t.Helper()
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	made := "QFI\xfbcreate -q -f qcow2 -F qcow2 -b " + image + " " + disk
	kept := func(what string) {
		t.Helper()
		if err := open(); err != nil || read(disk) != "kept" || read(vars) != "set" {
			t.Errorf("%s: %v", what, err)
		}
	}

	if err := open(); err != nil || read(disk) != made || read(vars) != "variables" {
		t.Fatalf("made: %v, %q", err, read(disk))
	}
	write(disk, "kept")
	write(vars, "set")
	kept("the next run")

	// A disk that is not there, or whose note is not, is of a run that ended while it made it.
	for _, name := range []string{diskName, baseName} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		if err := open(); err != nil || read(disk) != made {
			t.Errorf("without %s: %v, %q", name, err, read(disk))
		}
	}
	write(disk, "kept")

	// Another image is refused, by its time, its size or its path.
	at := time.Unix(1000, 0)
	for name, change := range map[string]func(){
		"time": func() { _ = os.Chtimes(image, at, at) },
		"size": func() {
			before, _ := os.Stat(image)
			write(image, "QFI\xfbmore")
			_ = os.Chtimes(image, before.ModTime(), before.ModTime())
		},
		"path": func() {
			other := image + "2"
			before, _ := os.Stat(image)
			write(other, read(image))
			_ = os.Chtimes(other, before.ModTime(), before.ModTime())
			b.c.Machines[0].File.Disk.Image = other
		},
	} {
		b.c.Machines[0].File.Disk.Image = image
		b.c.Fresh = true
		if err := open(); err != nil {
			t.Fatal(err)
		}
		b.c.Fresh = false
		write(disk, "kept")
		write(vars, "set")
		kept("before another " + name)
		change()
		if err := open(); !errors.Is(err, ErrImageChanged) || !strings.HasPrefix(err.Error(), "leaf: ") || read(disk) != "kept" {
			t.Errorf("another %s: %v", name, err)
		}
	}
	b.c.Machines[0].File.Disk.Image = image

	write(filepath.Join(dir, "other"), "a user's")
	b.c.Fresh = true
	err := open()
	if err != nil || read(disk) != made || read(vars) != "variables" || read(filepath.Join(dir, "other")) != "a user's" {
		t.Errorf("fresh: %v", err)
	}

	b.c.Fresh = false
	write(filepath.Join(dir, baseName), "{")
	if err := open(); err == nil || !strings.Contains(err.Error(), "--fresh") {
		t.Errorf("a note that is broken: %v", err)
	}
}

func TestTheImageIsNeverWrittenTo(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		b := newBench(t)
		disk := filepath.Join(b.c.Dir, "leaf", diskName)
		if err := os.MkdirAll(filepath.Dir(disk), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(disk, []byte("QFI\xfbmine"), 0o600); err != nil {
			t.Fatal(err)
		}
		b.c.Machines[0].File.Disk.Image, b.c.Fresh = disk, fresh
		_, err := New(t.Context(), b.c)
		text, _ := os.ReadFile(disk)
		if err == nil || !strings.Contains(err.Error(), "never written") || string(text) != "QFI\xfbmine" {
			t.Errorf("fresh %v: %v, %q", fresh, err, text)
		}
	}
}

func TestAQemuImgThatDoesNotMakeADisk(t *testing.T) {
	for image, want := range map[string]string{"bad": "the image is bad", "slow": "did not end in time"} {
		b := newBench(t)
		if err := os.WriteFile(b.c.Machines[0].File.Disk.Image, []byte("QFI\xfb"+image), 0o600); err != nil {
			t.Fatal(err)
		}
		got := make(chan error, 1)
		go func() {
			_, err := New(t.Context(), b.c)
			got <- err
		}()
		if image == "slow" {
			b.clock.Ring(t, imgTime)
		}
		if err := <-got; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", image, err)
		}
		if _, err := os.Stat(filepath.Join(b.c.Dir, "leaf", baseName)); err == nil {
			t.Errorf("%s: it is noted as made", image)
		}
	}
}

// Nor is an image where to begin anew would remove it, whichever device's place that is.
func TestAnImageWhereADevicesFilesAreMadeIsRefused(t *testing.T) {
	b := newBench(t)
	own := put(t, map[string][]byte{"devices/spine/disk.qcow2": []byte("QFI\xfb")})
	b.c.Machines[0].File.Disk.Image = filepath.Join(own, "devices", "spine", "disk.qcow2")
	if err := b.c.Check(); err == nil || !strings.Contains(err.Error(), "where the files of a device are made") {
		t.Errorf("got %v", err)
	}
}
