// SPDX-License-Identifier: Apache-2.0

// Package device runs enclosures of a network as programs in QEMU: the file that says how an image runs, the QEMU that is on
// this computer, and the command line. It knows no vendor and no product.
package device

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/libhootl/files/yamlfile"
)

// MaxBytes is the size of the file of a device at most.
const MaxBytes = 64 << 10

const (
	maxPorts     = 128
	maxE1000     = 112 // port cards: QEMU ends while the guest boots with some more
	manyVirtio   = 64  // port cards from which the interrupts of one processor do not do
	maxForwards  = 8
	maxMedia     = 4
	maxArguments = 32
	maxReady     = 64
)

// File says how an image runs.
type File struct {
	APIVersion  string            `yaml:"apiVersion"`
	Kind        string            `yaml:"kind"`
	Memory      Size              `yaml:"memory"`
	Processors  int               `yaml:"processors"` // 0 where the file says none: Machine.Processors has what it is
	Disk        Disk              `yaml:"disk"`
	Firmware    string            `yaml:"firmware"` // bios, uefi, or the path of a whole image
	Ports       Ports             `yaml:"ports"`
	Management  Management        `yaml:"management"`
	Media       []Medium          `yaml:"media"`
	Ready       string            `yaml:"ready"` // a text of the console, "" for ready as it starts
	ReadyWithin duration.Duration `yaml:"readyWithin"`
	Nested      bool              `yaml:"nested"` // the guest runs guests of its own
	Arguments   []string          `yaml:"arguments"`
}

// Disk is the image that the device starts from. It is never written to.
type Disk struct {
	Image  string `yaml:"image"`
	Format string `yaml:"format"`
	Bus    string `yaml:"bus"`
}

// Ports are the cards at the cables.
type Ports struct {
	Model string `yaml:"model"` // of the management card too
	Count *int   `yaml:"count"` // nil for up to the highest port that has a cable
}

// Management is the card by which a person reaches the device.
type Management struct {
	None    bool
	Forward map[string]Target // ports of the device by their names
}

// Target is a port of the device that is forwarded to.
type Target struct {
	Port     int
	Protocol string // tcp or udp
}

// UnmarshalYAML takes the word none, or forward with names and ports: a number is a TCP port, and as 161/udp it is of UDP.
func (m *Management) UnmarshalYAML(n *yaml.Node) error {
	wrong := errors.New("management: none, or forward with names and ports, as 22 or 161/udp")
	if n.Kind == yaml.ScalarNode && n.Value == "none" {
		m.None = true
		return nil
	}
	if n.Kind != yaml.MappingNode || len(n.Content) > 0 && (len(n.Content) != 2 || n.Content[0].Value != "forward") {
		return wrong
	}
	if len(n.Content) == 0 {
		return nil
	}
	var ports map[string]string // as YAML reads 010 as 8
	if n.Content[1].Decode(&ports) != nil {
		return wrong
	}
	m.Forward = map[string]Target{}
	for name, text := range ports {
		number, udp := strings.CutSuffix(text, "/udp")
		port, err := strconv.Atoi(number)
		if err != nil {
			return wrong
		}
		m.Forward[name] = Target{port, "tcp"}
		if udp {
			m.Forward[name] = Target{port, "udp"}
		}
	}
	return nil
}

// Medium is an image that the device can read.
type Medium struct {
	Image string `yaml:"image"` // %h in it is the name of the enclosure
	As    string `yaml:"as"`    // cdrom or usb
	Boot  bool   `yaml:"boot"`  // before the disk
}

// Size is a number of bytes that is written as 512MiB or 4GiB.
type Size int64

// UnmarshalText takes a whole number of MiB or GiB.
func (s *Size) UnmarshalText(text []byte) error {
	number, unit := string(text), 0
	if n, is := strings.CutSuffix(number, "MiB"); is {
		number, unit = n, 20
	} else if n, is := strings.CutSuffix(number, "GiB"); is {
		number, unit = n, 30
	}
	n, err := strconv.ParseUint(number, 10, 32) // so that no shift overflows
	if err != nil || unit == 0 {
		return fmt.Errorf("%q is no size, as 512MiB or 4GiB", text)
	}
	*s = Size(n) << unit //nolint:gosec // it has 32 bits
	return nil
}

// Read reads the file of a device and checks its values. Paths stay as they are written, and no image is looked at.
func Read(r io.Reader) (File, error) {
	f := File{Processors: unsaid, Disk: Disk{Format: "qcow2", Bus: "virtio"}, Firmware: "bios", Ports: Ports{Model: "virtio"},
		Ready: "login:", ReadyWithin: duration.Of(20 * time.Minute)}
	head := yamlfile.Head{Version: "flightpath/v0", Kind: "Device"}
	if err := yamlfile.Read(r, MaxBytes, head, nil, &f); err != nil {
		return File{}, err
	}
	if !f.Management.None && f.Management.Forward == nil {
		f.Management.Forward = map[string]Target{"ssh": {22, "tcp"}}
	}
	if err := f.check(); err != nil {
		return File{}, err
	}
	if f.Processors == unsaid {
		f.Processors = 0
	}
	return f, nil
}

const unsaid = math.MinInt // of Processors while the file is read, so that one that says 0 is refused

var forwardName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// own are the options of QEMU that set what flightpath sets.
var own = []string{"-netdev", "-nic", "-net", "-qmp", "-qmp-pretty", "-mon", "-monitor", "-serial", "-S", "-daemonize",
	"-incoming", "-snapshot", "-accel", "-sandbox"}

// keyed are the options of QEMU that a key of the file sets.
var keyed = map[string]string{"-m": "memory", "-smp": "processors", "-bios": "firmware", "-pflash": "firmware",
	"-cdrom": "media", "-hda": "disk.image"}

func (f *File) check() error {
	no := func(key, why string, args ...any) error {
		return fmt.Errorf("%s: "+why, append([]any{key}, args...)...)
	}
	switch {
	case f.Memory < 256<<20 || f.Memory > 64<<30:
		return no("memory", "256MiB to 64GiB")
	case f.Processors != unsaid && (f.Processors < 1 || f.Processors > 16):
		return no("processors", "1 to 16")
	case f.Disk.Image == "":
		return no("disk.image", "it is needed")
	case f.Disk.Format != "qcow2" && f.Disk.Format != "raw":
		return no("disk.format", "qcow2 or raw")
	case !slices.Contains([]string{"virtio", "sata", "ide"}, f.Disk.Bus):
		return no("disk.bus", "virtio, sata or ide")
	case f.Firmware == "":
		return no("firmware", "bios, uefi, or the path of an image")
	case f.Ports.Model != "virtio" && f.Ports.Model != "e1000":
		return no("ports.model", "virtio or e1000")
	case f.Ports.Count != nil && (*f.Ports.Count < 1 || *f.Ports.Count > maxPorts):
		return no("ports.count", "1 to %d", maxPorts)
	case f.Ports.Model == "e1000" && f.Ports.Count != nil && *f.Ports.Count > maxE1000:
		return no("ports.count", "%d at most with e1000, as QEMU ends with more: use virtio", maxE1000)
	case len(f.Management.Forward) > maxForwards:
		return no("management.forward", "%d at most", maxForwards)
	case len(f.Media) > maxMedia:
		return no("media", "%d at most", maxMedia)
	case len(f.Ready) > maxReady:
		return no("ready", "%d bytes at most", maxReady)
	case strings.ContainsAny(f.Ready, "\r\n"):
		return no("ready", "one line")
	case f.ReadyWithin.Duration < time.Second || f.ReadyWithin.Duration > 2*time.Hour:
		return no("readyWithin", "1s to 2h")
	case len(f.Arguments) > maxArguments:
		return no("arguments", "%d at most", maxArguments)
	}
	for _, name := range slices.Sorted(maps.Keys(f.Management.Forward)) {
		if !forwardName.MatchString(name) {
			return no("management.forward", "%q is no name of small letters, digits and -", name)
		}
		if port := f.Management.Forward[name].Port; port < 1 || port > 65535 {
			return no("management.forward."+name, "a port is 1 to 65535")
		}
	}
	boots, cdroms := 0, 0
	for i, m := range f.Media {
		key := "media[" + strconv.Itoa(i) + "]"
		switch {
		case m.Image == "":
			return no(key+".image", "it is needed")
		case m.As != "cdrom" && m.As != "usb":
			return no(key+".as", "cdrom or usb")
		case m.As == "cdrom":
			cdroms++
		}
		if m.Boot {
			boots++
		}
	}
	if boots > 1 {
		return no("media", "one boot at most")
	}
	if f.Disk.Bus == "ide" && cdroms > 3 {
		return no("media", "with an ide disk 3 cdroms at most")
	}
	for _, a := range f.Arguments {
		// QEMU takes an option with two dashes as with one.
		option := a
		if strings.HasPrefix(a, "--") {
			option = a[1:]
		}
		if slices.Contains(own, option) {
			return no("arguments", "%s is flightpath's to set", a)
		}
		if key, is := keyed[option]; is {
			return no("arguments", "%s: the key %s sets it", a, key)
		}
	}
	return nil
}

// Load reads the file of a device for one enclosure: paths are of the file's directory, %h is the enclosure, and every image
// is there. Each error begins with the path.
func Load(path, enclosure string) (File, error) {
	r, err := bounded.Open(path)
	if err != nil {
		return File{}, err
	}
	defer r.Close()
	f, err := Read(r)
	if err != nil {
		return File{}, yamlfile.At(path, err)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return File{}, err
	}
	of := func(name string) string {
		if filepath.IsAbs(name) {
			return name
		}
		return filepath.Join(dir, name)
	}
	f.Disk.Image = of(f.Disk.Image)
	images := []struct{ key, path, format string }{{"disk.image", f.Disk.Image, f.Disk.Format}}
	if f.Firmware != "bios" && f.Firmware != "uefi" {
		f.Firmware = of(f.Firmware)
		images = append(images, struct{ key, path, format string }{"firmware", f.Firmware, ""})
	}
	for i := range f.Media {
		m := &f.Media[i]
		m.Image = of(strings.ReplaceAll(m.Image, "%h", enclosure))
		images = append(images, struct{ key, path, format string }{"media[" + strconv.Itoa(i) + "].image", m.Image, ""})
	}
	for _, i := range images {
		if err := image(i.key, i.path, i.format); err != nil {
			return File{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	return f, nil
}

// The first bytes of the formats that are told apart.
var qcow2, vmdk = []byte("QFI\xfb"), []byte("KDMV")

// image checks that there is a file, and that it begins as one of the format does. "" is any.
func image(key, path, format string) error {
	r, err := bounded.Open(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s: there is no file %s", key, path)
	case errors.Is(err, bounded.ErrNotRegular):
		return fmt.Errorf("%s: %s is no regular file", key, path)
	case err != nil:
		return fmt.Errorf("%s: %w", key, err)
	}
	defer r.Close()
	start := make([]byte, 4)
	n, err := io.ReadFull(r, start)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%s: %w", key, err)
	}
	start = start[:n]
	if format == "qcow2" && !bytes.Equal(start, qcow2) ||
		format == "raw" && (bytes.Equal(start, qcow2) || bytes.Equal(start, vmdk)) {
		return fmt.Errorf("%s: %s is not %s by its first bytes", key, path, format)
	}
	return nil
}
