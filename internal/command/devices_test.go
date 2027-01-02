// SPDX-License-Identifier: Apache-2.0

package command

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/qemu/qemutest"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network/ether"
)

// plain is a QEMU that does nothing of its own but end when it is asked to, as a real one does.
type plain struct{ f *qemutest.Fake }

func (p plain) Answer(c qemutest.Command) bool {
	if c.Execute != "quit" {
		return false
	}
	p.f.Saw(c)
	p.f.Return(c, struct{}{})
	os.Exit(0)
	return true
}
func (plain) Told(json.RawMessage) bool { return false }
func (plain) Reset()                    {}

// playImg is qemu-img: it makes the disk that the last argument names.
func playImg(args []string) int {
	if os.WriteFile(args[len(args)-1], []byte("QFI\xfb"), 0o600) != nil {
		return 1
	}
	return 0
}

// devices has a directory with a network of three hosts at mgmt-leaf-1, which is a device by d.yaml, and a fake QEMU.
func devices(t *testing.T, more string) (dir string, program *qemutest.Program) {
	t.Helper()
	dir = isolate.SocketDir(t)
	program = qemutest.NewProgram(t, qemutest.Options{})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "qemu-img")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for name, text := range map[string]string{
		"mgmt.yaml": threeHosts("mgmt", "Ethernet 25", 1),
		"image":     "QFI\xfb",
		"d.yaml": "apiVersion: flightpath/v0\nkind: Device\nmemory: 256MiB\ndisk: {image: image}\n" +
			"management: none\n" + more,
		"nets.yaml": "apiVersion: flightpath/v0\nkind: Networks\nnetworks:\n  mgmt:\n    file: mgmt.yaml\n" +
			"    ethernet: {qemu: " + program.Path + ", devices: {mgmt-leaf-1: d.yaml}}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, program
}

func TestCheckStartsNothing(t *testing.T) {
	dir, program := devices(t, "")
	mgmt, run0, device := filepath.Join(dir, "mgmt.yaml"), filepath.Join(dir, "run"), "mgmt-leaf-1="+filepath.Join(dir, "d.yaml")
	for _, args := range [][]string{
		{"ethernet", mgmt, "--qemu", program.Path, "--device", device},
		{"serve", mgmt, "--qemu", program.Path, "--device", device, "--fresh"},
		{"serve", "--networks", filepath.Join(dir, "nets.yaml"), "--driven"}, // whose clock the API holds to the real time
	} {
		var stdout, stderr strings.Builder
		code := run(t.Context(), append(args, "--dir", run0, "--check"), &stdout, &stderr)
		lines := slices.DeleteFunc(strings.Split(strings.TrimSpace(stdout.String()), "\n"),
			func(l string) bool { return strings.Contains(l, "no KVM") })
		want := []string{"mgmt-leaf-1: d.yaml, image (qcow2), 256 MiB, 1 processors, 3 port cards, ",
			"memory: 256 MiB for 1 devices"}
		if code != 0 || !slices.EqualFunc(lines, want, strings.HasPrefix) {
			t.Errorf("%v: %d, %q, %s", args, code, lines, stderr.String())
		}
	}
	for _, name := range []string{"devices", "console"} {
		if _, err := os.Stat(filepath.Join(run0, "mgmt", name)); !os.IsNotExist(err) {
			t.Errorf("%s was made: %v", name, err)
		}
	}
}

func TestDevicesThatTheCommandLineRefuses(t *testing.T) {
	dir, program := devices(t, "")
	mgmt, device := filepath.Join(dir, "mgmt.yaml"), "mgmt-leaf-1="+filepath.Join(dir, "d.yaml")
	nets, err := os.ReadFile(filepath.Join(dir, "nets.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pods := filepath.Join(dir, "pods.yaml")
	text := strings.Replace(string(nets), "networks:", "pods: {p1: [mgmt-leaf-1]}\nnetworks:", 1)
	text = strings.Replace(text, "ethernet: {", "ethernet: {spine: 127.0.0.1:1, remoteListen: 127.0.0.1:0, ", 1)
	if err := os.WriteFile(pods, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"ethernet", mgmt, "--device", "mgmt-leaf-1"}, "ENCLOSURE=FILE"},
		{[]string{"ethernet", mgmt, "--device", device, "--device", device}, "mgmt-leaf-1 is given twice"},
		{[]string{"ethernet", mgmt, "--qemu", program.Path, "--device", "x=" + dir}, "--device: x: no enclosure"},
		{[]string{"serve", "--networks", pods, "--part", "p1"}, "split"},
	} {
		var stdout, stderr strings.Builder
		code := run(t.Context(), append(c.args, "--dir", filepath.Join(dir, "run")), &stdout, &stderr)
		if code != exitcode.Usage || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("%v: %d, %s", c.args, code, stderr.String())
		}
	}
}

// The network is up once its QEMU runs, long before the guest has booted, and the QEMU goes with flightpath however that ends.
func TestAServeWithADevice(t *testing.T) {
	dir, program := devices(t, "readyWithin: 1s\n")
	d := &driven{T: t, args: []string{"serve", "--networks", filepath.Join(dir, "nets.yaml"), "--dir", filepath.Join(dir, "run")}}
	stop := d.start()
	defer stop()
	first := program.Next()
	if commands := first.SyncFull(); !slices.ContainsFunc(commands, func(c string) bool { return strings.HasPrefix(c, "cont") }) {
		t.Errorf("it was up before its guest ran: %q", commands)
	}
	if links := d.does("GET", "/v0/status", ""); !strings.Contains(asText(links), "booting") {
		t.Errorf("no cable says that its end boots: %v", links)
	}
	if _, err := os.Stat(filepath.Join(dir, "run", "mgmt", "console", "mgmt-leaf-1")); err != nil {
		t.Error(err)
	}
	seq := d.seq()
	if late := "mgmt-leaf-1 is not ready after 1s"; !strings.Contains(asText(d.status()), late) {
		d.after(seq, late, func(object) bool { return strings.Contains(asText(d.status()), late) })
	}
	// Of its four ports three have a card, so no plug goes into the fourth.
	d.refused("POST", "/v0/facts/link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4"}`, 400, "invalid")
	// The API has it as it has the others, and what no device can do is refused.
	status := asText(d.status())
	for _, want := range []string{`"state":"booting"`, `"console":"` + filepath.Join(dir, "run", "mgmt", "console"),
		`"device-ports-unseen"`} {
		if !strings.Contains(status, want) {
			t.Errorf("no %s in %s", want, status)
		}
	}
	d.refused("POST", "/v0/networks/fault", `{"network": "mgmt", "kind": "switch-stop", "of": "mgmt-leaf-1", "on": true}`,
		409, "no-switch")
	d.refused("POST", "/v0/snapshot", `{}`, 409, "devices")
	d.act("feed", `{"feed": "mgmt-leaf-1", "on": false}`)
	gone(t, first)
	if status := asText(d.status()); !strings.Contains(status, `"state":"off"`) {
		t.Errorf("without power: %s", status)
	}
	d.act("feed", `{"feed": "mgmt-leaf-1", "on": true}`)
	second := program.Next()
	d.end(syscall.SIGKILL)
	gone(t, second)

	// --fresh begins the disk anew.
	disk := filepath.Join(dir, "run", "mgmt", "devices", "mgmt-leaf-1", "disk.qcow2")
	if err := os.WriteFile(disk, []byte("QFI\xfbwritten by the guest"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.args = append(d.args, "--fresh")
	defer d.start()()
	program.Next()
	if text, err := os.ReadFile(disk); err != nil || string(text) != "QFI\xfb" {
		t.Errorf("the disk is %q, %v", text, err)
	}
}

func gone(t *testing.T, p *qemutest.Proc) {
	t.Helper()
	await.Within(t, p.Gone, "the QEMU is gone")
}

func asText(o object) string {
	text, err := json.Marshal(o)
	if err != nil {
		panic(err)
	}
	return string(text)
}

// The limits of one program hold for the devices of all its Ethernets together.
func TestTheDevicesOfAllNetworksTogether(t *testing.T) {
	t.Parallel()
	half := ether.Plan{Cards: map[string]int{}, Memory: 3, Computer: 5}
	for i := range ether.MaxDevices/2 + 1 {
		half.Cards[fmt.Sprint("sw", i)] = 1
	}
	other := ether.Plan{Cards: map[string]int{}, Memory: 3, Computer: 5}
	for name := range half.Cards {
		other.Cards["other-"+name] = 1
	}
	for _, c := range []struct {
		plans []ether.Plan
		want  string
	}{
		{[]ether.Plan{half, other}, "34 devices, and 32 are the most"},
		{[]ether.Plan{{Memory: 3, Computer: 5}, {Memory: 3, Computer: 5}}, "and this computer has"},
		{[]ether.Plan{half}, ""},
	} {
		err := (&serveConfig{plans: c.plans}).together(map[fabric.End]bool{})
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}
