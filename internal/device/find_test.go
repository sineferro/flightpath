// SPDX-License-Identifier: Apache-2.0

package device

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFind(t *testing.T) {
	dir := put(t, map[string][]byte{"q/bin/qemu-system-x86_64": nil, "q/bin/qemu-img": nil,
		"q/share/qemu/edk2-x86_64-code.fd": nil, "q/share/qemu/edk2-i386-vars.fd": nil,
		"lone/qemu-system-x86_64": nil, "path/qemu-img": nil,
		"kvm/dev/kvm": nil, "kvm/sys/module/kvm_amd/parameters/nested": []byte("1\n"),
		"intel/dev/kvm": nil, "intel/sys/module/kvm_intel/parameters/nested": []byte("Y\n"),
		"kvm/proc/meminfo": []byte("MemTotal:       4096 kB\nMemFree: 1 kB\n"),
		"flat/dev/kvm":     nil, "flat/sys/module/kvm_intel/parameters/nested": []byte("N\n")})
	at := func(name string) string { return filepath.Join(dir, name) }
	t.Setenv("PATH", at("q/bin"))
	qemu := at("q/bin/qemu-system-x86_64")

	got, err := find("", "linux", "amd64", at("kvm"))
	want := Tools{QEMU: qemu, Img: at("q/bin/qemu-img"), Accelerator: "kvm:tcg", Nested: true, Memory: 4 << 20,
		Code: at("q/share/qemu/edk2-x86_64-code.fd"), Vars: at("q/share/qemu/edk2-i386-vars.fd")}
	if err != nil || got != want {
		t.Errorf("%+v, %v", got, err)
	}
	for _, c := range []struct {
		goos, goarch, root, accelerator string
		nested, why                     bool
	}{
		{"linux", "amd64", "intel", "kvm:tcg", true, false},
		{"linux", "amd64", "flat", "kvm:tcg", false, false},
		{"linux", "amd64", "none", "tcg", false, true},
		{"linux", "arm64", "kvm", "tcg", false, false},
		{"darwin", "amd64", "kvm", "hvf:tcg", false, false},
		{"freebsd", "amd64", "kvm", "tcg", false, false},
	} {
		got, err := find(qemu, c.goos, c.goarch, at(c.root))
		if err != nil || got.Accelerator != c.accelerator || got.Nested != c.nested || (got.NoKVM != nil) != c.why {
			t.Errorf("%s/%s with %s: %+v, %v", c.goos, c.goarch, c.root, got, err)
		}
	}

	t.Setenv("PATH", at("path"))
	got, err = find(at("lone/qemu-system-x86_64"), "linux", "amd64", at("kvm"))
	if err != nil || got.Img != at("path/qemu-img") || got.Code != "" || got.Vars != "" {
		t.Errorf("QEMU by itself: %+v, %v", got, err)
	}
	if _, err := find("", "linux", "amd64", dir); err == nil || !strings.Contains(err.Error(), "qemu-system-x86_64") {
		t.Errorf("no QEMU: %v", err)
	}
	t.Setenv("PATH", "")
	_, err = find(at("lone/qemu-system-x86_64"), "linux", "amd64", dir)
	if err == nil || !strings.Contains(err.Error(), "qemu-img") {
		t.Errorf("no qemu-img: %v", err)
	}
}

func TestWhatTheToolsCannotDo(t *testing.T) {
	uefi, nested := File{Firmware: "uefi"}, File{Firmware: "bios", Nested: true}
	all := Tools{Code: "c", Vars: "v", Nested: true}
	for _, f := range []File{uefi, nested, {Firmware: "bios"}} {
		if err := all.Can(f); err != nil {
			t.Error(err)
		}
	}
	if err := (Tools{}).Can(File{Firmware: "/whole.fd"}); err != nil {
		t.Error(err)
	}
	for _, c := range []struct {
		f    File
		want string
	}{{uefi, "firmware: uefi: "}, {nested, "nested: "}} {
		if err := (Tools{}).Can(c.f); err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("%v, want %s", err, c.want)
		}
	}
}
