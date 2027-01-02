// SPDX-License-Identifier: Apache-2.0

package device

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
)

const head = "apiVersion: flightpath/v0\nkind: Device\n"

// short is the least that a file says.
const short = head + "memory: 4GiB\ndisk: {image: disk.img}\n"

var qcow2Start = []byte("QFI\xfb\x00\x00\x00\x03")

func TestAFileHasWhatItDoesNotSay(t *testing.T) {
	got, err := Read(strings.NewReader(short))
	want := File{APIVersion: "flightpath/v0", Kind: "Device", Memory: 4 << 30,
		Disk:     Disk{Image: "disk.img", Format: "qcow2", Bus: "virtio"},
		Firmware: "bios", Ports: Ports{Model: "virtio"}, Management: Management{Forward: map[string]Target{"ssh": {22, "tcp"}}},
		Ready: "login:", ReadyWithin: duration.Of(20 * time.Minute)}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestAFileSays(t *testing.T) {
	count := 32
	got, err := Read(strings.NewReader(head + `memory: 256MiB
processors: 16
disk: {image: a.raw, format: raw, bus: ide}
firmware: uefi
ports: {model: e1000, count: 32}
management: none
media: [{image: "day0/%h.iso", as: cdrom, boot: true}, {image: b.img, as: usb}]
ready: ""
readyWithin: 2h
nested: true
arguments: [-smbios, "type=1,product=X"]
`))
	want := File{APIVersion: "flightpath/v0", Kind: "Device", Memory: 256 << 20, Processors: 16,
		Disk:     Disk{Image: "a.raw", Format: "raw", Bus: "ide"},
		Firmware: "uefi", Ports: Ports{Model: "e1000", Count: &count}, Management: Management{None: true},
		Media: []Medium{{Image: "day0/%h.iso", As: "cdrom", Boot: true}, {Image: "b.img", As: "usb"}},
		Ready: "", ReadyWithin: duration.Of(2 * time.Hour), Nested: true, Arguments: []string{"-smbios", "type=1,product=X"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
	for text, want := range map[string]map[string]Target{"{}": {"ssh": {22, "tcp"}}, "{forward: {}}": {},
		"{forward: {web: 080}}": {"web": {80, "tcp"}}, "{forward: {snmp: 161/udp, agent: 161}}": {
			"snmp": {161, "udp"}, "agent": {161, "tcp"}}} {
		got, err := Read(strings.NewReader(short + "management: " + text + "\n"))
		if err != nil || !reflect.DeepEqual(got.Management.Forward, want) {
			t.Errorf("%s: %v, %v", text, got.Management.Forward, err)
		}
	}
}

func TestAValueThatIsRefused(t *testing.T) {
	many := func(n int, item string) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+", ", n), ", ") + "]"
	}
	set := func(line string) string {
		key, _, _ := strings.Cut(line, ":")
		var kept []string
		for _, l := range strings.Split(strings.TrimSuffix(short, "\n"), "\n") {
			if !strings.HasPrefix(l, key+":") {
				kept = append(kept, l)
			}
		}
		return strings.Join(append(kept, line), "\n") + "\n"
	}
	for _, c := range []struct{ file, want string }{
		{head + "disk: {image: a}\n", "memory: 256MiB to 64GiB"},
		{set("memory: 255MiB"), "memory: 256MiB to 64GiB"},
		{set("memory: 65GiB"), "memory: 256MiB to 64GiB"},
		{set("memory: 4GB"), `"4GB" is no size, as 512MiB or 4GiB`},
		{set("memory: 99999999999999999GiB"), "is no size"},
		{set("processors: 0"), "processors: 1 to 16"},
		{set("processors: 17"), "processors: 1 to 16"},
		{head + "memory: 4GiB\n", "disk.image: it is needed"},
		{set("disk: {image: a, format: vmdk}"), "disk.format: qcow2 or raw"},
		{set("disk: {image: a, bus: scsi}"), "disk.bus: virtio, sata or ide"},
		{set(`firmware: ""`), "firmware: bios, uefi, or the path of an image"},
		{set("ports: {model: rtl8139}"), "ports.model: virtio or e1000"},
		{set("ports: {count: 0}"), "ports.count: 1 to 128"},
		{set("ports: {count: 129}"), "ports.count: 1 to 128"},
		{set("management: off"), "none, or forward"},
		{set("management: {forwards: {}}"), "none, or forward"},
		{set("management: {forward: {ssh: 0x16}}"), "none, or forward"},
		{set("management: {forward: {ssh: 0}}"), "management.forward.ssh: a port is 1 to 65535"},
		{set("management: {forward: {ssh: 65536}}"), "management.forward.ssh: a port is 1 to 65535"},
		{set("management: {forward: {snmp: 0/udp}}"), "management.forward.snmp: a port is 1 to 65535"},
		{set("management: {forward: {snmp: 161/tcp}}"), "none, or forward"},
		{set("management: {forward: {snmp: /udp}}"), "none, or forward"},
		{set("management: {forward: {Web UI: 80}}"), `management.forward: "Web UI" is no name`},
		{set("management: {forward: {a: 1, b: 2, c: 3, d: 4, e: 5, f: 6, g: 7, h: 8, i: 9}}"), "management.forward: 8 at most"},
		{set("media: " + many(5, "{image: a, as: usb}")), "media: 4 at most"},
		{set("media: [{as: usb}]"), "media[0].image: it is needed"},
		{set("media: [{image: a, as: floppy}]"), "media[0].as: cdrom or usb"},
		{set("media: [{image: a, as: usb, boot: true}, {image: b, as: usb, boot: true}]"), "media: one boot at most"},
		{head + "memory: 4GiB\ndisk: {image: a, bus: ide}\nmedia: " + many(4, "{image: a, as: cdrom}") + "\n",
			"media: with an ide disk 3 cdroms at most"},
		{set(`ready: "` + strings.Repeat("x", 65) + `"`), "ready: 64 bytes at most"},
		{set(`ready: "a\nb"`), "ready: one line"},
		{set("readyWithin: 999ms"), "readyWithin: 1s to 2h"},
		{set("readyWithin: 2h1s"), "readyWithin: 1s to 2h"},
		{set("arguments: " + many(33, "x")), "arguments: 32 at most"},
		{set("ports: {model: e1000, count: 113}"), "ports.count: 112 at most with e1000"},
		{set("colour: red"), "unknown field"},
		{strings.Replace(short, "kind: Device", "kind: Networks", 1), "wrong kind"},
		{short + "#" + strings.Repeat("x", MaxBytes), "limit"},
	} {
		if _, err := Read(strings.NewReader(c.file)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.80q: %v, want %s", c.file, err, c.want)
		}
	}
	for _, option := range []string{"-netdev", "-nic", "-net", "-qmp", "-qmp-pretty", "-mon", "-monitor", "-serial", "-S",
		"-daemonize", "-incoming", "-snapshot", "-accel", "-sandbox", "--netdev"} {
		_, err := Read(strings.NewReader(set("arguments: [" + option + ", x]")))
		if err == nil || !strings.Contains(err.Error(), "arguments: "+option+" is flightpath's to set") {
			t.Errorf("%s: %v", option, err)
		}
	}
}

// What the file has a key for is said there, where it is counted and checked.
func TestArgumentsThatAKeySays(t *testing.T) {
	for option, key := range map[string]string{"-m": "memory", "--m": "memory", "-smp": "processors", "-bios": "firmware",
		"-pflash": "firmware", "-cdrom": "media", "-hda": "disk.image"} {
		_, err := Read(strings.NewReader(short + "arguments: [" + option + ", x]\n"))
		if want := "arguments: " + option + ": the key " + key + " sets it"; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %s", option, err, want)
		}
	}
	if _, err := Read(strings.NewReader(short + "ports: {model: e1000, count: 112}\n")); err != nil {
		t.Error(err)
	}
}

// put writes files below a directory of the test.
func put(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, b := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestImagesAreThereAndWhatTheyAreSaidToBe(t *testing.T) {
	file := head + `memory: 4GiB
disk: {image: disk.img}
firmware: whole.fd
media: [{image: "day0/%h.iso", as: cdrom}]
`
	dir := put(t, map[string][]byte{"sw.yaml": []byte(file), "disk.img": qcow2Start, "whole.fd": nil, "day0/leaf-1.iso": nil})
	got, err := Load(filepath.Join(dir, "sw.yaml"), "leaf-1")
	if err != nil || got.Disk.Image != filepath.Join(dir, "disk.img") || got.Firmware != filepath.Join(dir, "whole.fd") ||
		got.Media[0].Image != filepath.Join(dir, "day0/leaf-1.iso") {
		t.Errorf("%+v, %v", got, err)
	}
	for _, c := range []struct {
		what, enclosure, disk, format, want string
		start                               []byte
	}{
		{what: "a medium of another", enclosure: "leaf-2", want: "media[0].image: there is no file DIR/day0/leaf-2.iso"},
		{what: "no image", disk: "gone", want: "disk.image: there is no file DIR/gone"},
		{what: "a directory", disk: "day0", want: "disk.image: DIR/day0 is no regular file"},
		{what: "not qcow2", start: []byte("raw"), want: "disk.image: DIR/disk.img is not qcow2 by its first bytes"},
		{what: "qcow2 as raw", format: "raw", want: "disk.image: DIR/disk.img is not raw by its first bytes"},
		{what: "vmdk as raw", format: "raw", start: []byte("KDMV\x01"), want: "is not raw by its first bytes"},
	} {
		text, start := file, qcow2Start
		if c.disk != "" {
			text = strings.Replace(text, "image: disk.img", "image: "+c.disk, 1)
		}
		if c.format != "" {
			text = strings.Replace(text, "image: disk.img", "image: disk.img, format: "+c.format, 1)
		}
		if c.start != nil {
			start = c.start
		}
		if c.enclosure == "" {
			c.enclosure = "leaf-1"
		}
		for name, b := range map[string][]byte{"sw.yaml": []byte(text), "disk.img": start} {
			if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(dir, "sw.yaml")
		_, err := Load(path, c.enclosure)
		if want := strings.ReplaceAll(c.want, "DIR", dir); err == nil || !strings.HasPrefix(err.Error(), path+": ") ||
			!strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %s", c.what, err, want)
		}
	}
	if _, err := Load(filepath.Join(dir, "none.yaml"), "leaf-1"); err == nil {
		t.Error("a file that is not there")
	}
}

// The examples of the guide are read, with images that stand in for theirs, and give a command line.
func TestExamples(t *testing.T) {
	all := examples(t)
	if len(all) != 4 {
		t.Fatalf("%d examples", len(all))
	}
	for name, text := range all {
		f, err := Read(bytes.NewReader(text))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		files := map[string][]byte{name: text, f.Disk.Image: qcow2Start}
		for _, m := range f.Media {
			files[strings.ReplaceAll(m.Image, "%h", "leaf-1")] = nil
		}
		loaded, err := Load(filepath.Join(put(t, files), name), "leaf-1")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if args := (Machine{File: loaded, Enclosure: "leaf-1", Ports: []string{"swp1"}}).Args(); len(args) == 0 {
			t.Errorf("%s: no command line", name)
		}
	}
}

func examples(t testing.TB) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob("../../docs/guides/devices/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	all := map[string][]byte{}
	for _, path := range paths {
		if all[filepath.Base(path)], err = os.ReadFile(path); err != nil {
			t.Fatal(err)
		}
	}
	return all
}

func FuzzRead(f *testing.F) {
	for _, text := range examples(f) {
		f.Add(text)
	}
	f.Add([]byte(short + "management: none\nports: {count: 3}\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := Read(bytes.NewReader(b))
		if err != nil {
			return
		}
		if got.Memory < 256<<20 || got.Memory > 64<<30 || got.Processors < 0 || got.Processors > 16 || got.Disk.Image == "" ||
			len(got.Media) > 4 || len(got.Arguments) > 32 || len(got.Management.Forward) > 8 {
			t.Errorf("%+v is accepted", got)
		}
		(Machine{File: got, Enclosure: "a", Ports: []string{"swp1"}}).Args()
	})
}
