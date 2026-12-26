// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/rails"
)

func TestFamily(t *testing.T) {
	for technology, want := range map[string]string{"NDR": InfiniBand, "Ethernet 25": Ethernet, "NVLink": NVLink, "NRD": ""} {
		if got, err := Family(technology); got != want || (err != nil) != (want == "") {
			t.Errorf("%s is %q, %v", technology, got, err)
		}
	}
}

// Each kind of network calls its ports by its own names, which its file has and is read by.
func TestPortNames(t *testing.T) {
	planes := []rails.Label{{Plane: 1}, {Plane: 2}, {Plane: 1}, {Plane: 2}}
	railed := []rails.Label{{Rail: 1, Plane: 1}, {Rail: 1, Plane: 2}, {Rail: 2, Plane: 1}, {Rail: 2, Plane: 2}}
	for _, c := range []struct {
		technology string
		adapters   []rails.Label
		want       string
	}{
		{"Ethernet 25", planes, "eth0 eth1 eth2 eth3 swp1"},
		{"NDR", railed, "hca0 hca1 hca2 hca3 p1"},
		{"NVLink", railed, "gpu0-nvlink0 gpu0-nvlink1 gpu1-nvlink0 gpu1-nvlink1 p1"},
		{"NVLink", planes, "gpu0-nvlink0 gpu0-nvlink1 gpu1-nvlink0 gpu1-nvlink1 p1"},
	} {
		d := &Design{Technology: c.technology, Lanes: 1, Network: &Network{Adapters: c.adapters, Hosts: []Host{{Name: "tray"}},
			Switches: []Switch{{Name: "sw", Level: 1, Plane: 1, Ports: 4}}}}
		name, got := d.PortNames(), []string{}
		for port := 1; port <= 4; port++ {
			d.join("tray", port, "sw", port)
			got = append(got, name(End{"tray", port}))
		}
		if got = append(got, name(End{"sw", 1})); strings.Join(got, " ") != c.want {
			t.Errorf("%s with %v: %v, want %s", c.technology, c.adapters, got, c.want)
		}
		var text bytes.Buffer
		if err := d.Write(&text, ""); err != nil || !strings.Contains(text.String(), `"tray/`+c.want[:3]) {
			t.Errorf("%v\n%s", err, &text)
		}
		if back, err := Read(&text); err != nil || !slices.Equal(back.Cables, d.Cables) {
			t.Errorf("%s: %+v, %v", c.technology, back, err)
		}
	}
}

// Two GPUs would have one name.
func TestSomeAdaptersWithARail(t *testing.T) {
	text := strings.NewReplacer("technology: NDR", "technology: NVLink", "  - {plane: 1}\n",
		"  - {plane: 1}\n  - {rail: 1, plane: 1}\n", "hca0", "gpu0-nvlink0").Replace(small)
	if d, err := Read(strings.NewReader(text)); !errors.Is(err, ErrBroken) || !strings.Contains(err.Error(), "all have a rail") {
		t.Errorf("%+v, %v", d, err)
	}
}

// The switches of a network that is made have its name before their own, in each shape, and the hosts have not.
func TestNamed(t *testing.T) {
	for _, a := range []Ask{{Hosts: 4, Radix: 8}, {Hosts: 8, Rails: 2, Radix: 8, Planes: 2},
		{Hosts: 72, Radix: 7, Shape: Classic}} {
		bare, err := Make(a)
		if err != nil {
			t.Fatal(err)
		}
		a.Name = "compute"
		d, err := Make(a)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.check(); err != nil || !slices.Equal(d.Hosts, bare.Hosts) {
			t.Errorf("%+v: %v, hosts %v", a, err, d.Hosts)
		}
		for i, s := range d.Switches {
			if s.Name != "compute-"+bare.Switches[i].Name {
				t.Errorf("%s has become %s", bare.Switches[i].Name, s.Name)
			}
		}
		for i, c := range d.Cables {
			if c.B.Name != "compute-"+bare.Cables[i].B.Name {
				t.Errorf("%+v has become %+v", bare.Cables[i], c)
			}
		}
	}
}
