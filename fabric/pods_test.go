// SPDX-License-Identifier: Apache-2.0

package fabric

import (
	"maps"
	"strings"
	"testing"
)

func cablesOf(texts ...string) (all []Link) {
	end := func(text string) End { box, port, _ := strings.Cut(text, "/"); return End{box, port} }
	for _, text := range texts {
		a, b, _ := strings.Cut(text, " ")
		all = append(all, Link{A: end(a), B: end(b), Up: true})
	}
	return all
}

func isSwitch(e End) bool { return strings.HasPrefix(e.Port, "swp") }

func TestDivide(t *testing.T) {
	cables := cablesOf("h1/eth0 l1/swp1", "h2/eth0 l2/swp1", "h3/eth0 s1/swp9", "l1/swp2 s1/swp1", "l2/swp2 s1/swp2")
	parts, err := Pods{"p1": {"l1", "a-power-shelf"}, "p2": {"h2", "l2"}}.Divide(cables, isSwitch)
	want := Parts{"h1": "p1", "l1": "p1", "h2": "p2", "l2": "p2", "h3": Spine, "s1": Spine}
	if err != nil || !maps.Equal(parts, want) {
		t.Fatalf("%v, %v", parts, err)
	}
	for part, count := range map[string]int{"p1": 2, "p2": 2, Spine: 3, "p3": 0} {
		if own := parts.Own(part, cables); len(own) != count {
			t.Errorf("%s has %v", part, own)
		}
	}
	if own := parts.Own("p1", cables); own[0] != cables[0] || own[1] != cables[3] {
		t.Errorf("p1 has %v", own)
	}
	for says, c := range map[string]struct {
		pods   Pods
		cables []Link
	}{
		"the cable from l1/swp3 to l2/swp3 leads from the pod p1 to the pod p2": {
			Pods{"p1": {"l1"}, "p2": {"l2"}}, cablesOf("l1/swp3 l2/swp3")},
		"the cable from h1/eth1 to l2/swp4 leads from p1 to p2, and a host": {
			Pods{"p1": {"l1"}, "p2": {"l2"}}, cablesOf("h1/eth0 l1/swp1", "h1/eth1 l2/swp4")},
		"the cable from h3/eth0 to s1/swp9 leads from p1 to spine, and a host": {
			Pods{"p1": {"h3", "l1"}}, cablesOf("h3/eth0 s1/swp9", "l1/swp2 s1/swp1")},
		"l1 is in the pods p1 and p2": {Pods{"p1": {"l1"}, "p2": {"l1"}}, nil},
		`"spine" is no name of a pod`: {Pods{"spine": {"l1"}}, nil},
	} {
		if _, err := c.pods.Divide(c.cables, isSwitch); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%v, want %q", err, says)
		}
	}
}

// A rack that is a pod by itself has an NVLink domain of its own, and its hosts are at leaves of others.
func TestAPodWithoutASwitch(t *testing.T) {
	pods := Pods{"p1": {"l1"}, "rack": {"tray1", "tray2", "nvswitch"}}
	ethernet := cablesOf("tray1/eth0 l1/swp1", "tray2/eth0 s1/swp2", "l1/swp2 s1/swp1")
	parts, err := pods.Divide(ethernet, isSwitch)
	if want := (Parts{"tray1": "p1", "l1": "p1", "tray2": Spine, "s1": Spine}); err != nil || !maps.Equal(parts, want) {
		t.Errorf("%v, %v", parts, err)
	}
	parts, err = pods.Divide(cablesOf("tray1/nvl0 nvswitch/swp1", "tray2/nvl0 nvswitch/swp2"), isSwitch)
	if want := (Parts{"tray1": "rack", "tray2": "rack", "nvswitch": "rack"}); err != nil || !maps.Equal(parts, want) {
		t.Errorf("%v, %v", parts, err)
	}
}
