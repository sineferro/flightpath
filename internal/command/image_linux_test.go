// SPDX-License-Identifier: Apache-2.0

package command

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
)

// The image has all that a fabric takes, and needs no network. An ibsim without the patches has no room for nine cards.
func TestImage(t *testing.T) {
	image := os.Getenv("FLIGHTPATH_IMAGE")
	if image == "" {
		t.Skip("FLIGHTPATH_IMAGE names no image: scripts/test-image.sh does")
	}
	dir := t.TempDir()
	nine := strings.NewReplacer("1..3", "1..9", "ports: 4", "ports: 9").Replace(threeHosts("ib", "NDR", 4))
	if err := os.WriteFile(filepath.Join(dir, "ib.yaml"), []byte(nine), 0o600); err != nil {
		t.Fatal(err)
	}
	const cards = 9
	args := []string{"run", "--rm", "--network", "none", "--volume", dir + ":/run/site", image, "infiniband", "/run/site/ib.yaml",
		"--dir", "/run/ib", "--ibsim", "/usr/bin/ibsim", "--umad2sim", "/usr/lib/umad2sim/libumad2sim.so",
		"--opensm", "/usr/sbin/opensm", "--data-listen", "127.0.0.1:8432"}
	for i := range cards {
		args = append(args, "--data-port", fmt.Sprintf("host-%d/hca0", i+1))
	}
	cmd := exec.CommandContext(standin.Context(t), os.Getenv("FLIGHTPATH_CONTAINERS"), args...)
	cmd.Stderr = t.Output()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var line struct{ Networks map[string]site.At }
	if err := json.NewDecoder(out).Decode(&line); err != nil || line.Networks["ib"].InfiniBand.Environment["SIM_HOST"] == "" ||
		len(line.Networks["ib"].InfiniBand.GUIDs) != cards {
		t.Errorf("it is ready with %v, %v", line, err)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}

// The image has a QEMU for devices: the network is up only once the QEMU of each runs its guest, which here is an empty disk.
func TestImageRunsADevice(t *testing.T) {
	image := os.Getenv("FLIGHTPATH_IMAGE")
	if image == "" {
		t.Skip("FLIGHTPATH_IMAGE names no image: scripts/test-image.sh does")
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"mgmt.yaml": "apiVersion: flightpath/v0\nkind: Network\ntechnology: Ethernet 25\nlanes: 1\nadapters: [{plane: 1}]\n" +
			"hosts: {host-1: {}}\nswitches: {leaf-1: {level: 1, plane: 1, ports: 4}}\n" +
			"cables: [{a: host-1/eth0, b: leaf-1/swp1}]\n",
		"device.yaml": "apiVersion: flightpath/v0\nkind: Device\nmemory: 256MiB\n" +
			"disk: {image: disk.raw, format: raw}\nready: \"\"\n",
		"disk.raw": strings.Repeat("\x00", 1<<20),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(standin.Context(t), os.Getenv("FLIGHTPATH_CONTAINERS"), "run", "--rm", "--network", "none",
		"--volume", dir+":/run/site", image, "ethernet", "/run/site/mgmt.yaml", "--dir", "/run/eth",
		"--device", "leaf-1=/run/site/device.yaml")
	cmd.Stderr = t.Output()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var line struct{ Networks map[string]site.At }
	if err := json.NewDecoder(out).Decode(&line); err != nil || line.Networks["mgmt"].Ethernet == nil {
		t.Errorf("it is ready with %v, %v", line, err)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}
