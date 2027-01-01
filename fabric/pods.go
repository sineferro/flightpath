// SPDX-License-Identifier: Apache-2.0

package fabric

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
)

// Pods names the enclosures of each pod of a site, by which a network can be split over several programs: one for each pod, and
// one for the Spine.
type Pods map[string][]string

// Spine is the part of what is in no pod. No pod has this name.
const Spine = "spine"

// Parts is the part of each enclosure: the name of a pod, or Spine.
type Parts map[string]string

// Divide gives the part of each enclosure that the cables end at. A host that no pod names is in the part of its first switch,
// and so is one of a pod without a switch of this network, as a rack may be: that pod takes no part in the network's split.
// It refuses a cable that no trunk can be: one between two pods, and one of a host whose switch is in another part. What the
// pods name and no cable ends at is passed over, as it may be of another network.
func (p Pods) Divide(cables []Link, isSwitch func(End) bool) (Parts, error) {
	named := Parts{}
	for _, pod := range slices.Sorted(maps.Keys(p)) {
		if pod == Spine || pod == "" {
			return nil, fmt.Errorf("fabric: %q is no name of a pod: it is what is in none", pod)
		}
		for _, name := range p[pod] {
			if was, is := named[name]; is && was != pod {
				return nil, fmt.Errorf("fabric: %s is in the pods %s and %s", name, was, pod)
			}
			named[name] = pod
		}
	}
	switched := map[string]bool{}
	for _, l := range cables {
		for _, e := range []End{l.A, l.B} {
			if isSwitch(e) {
				switched[named[e.Enclosure]] = true
			}
		}
	}
	maps.DeleteFunc(named, func(_, pod string) bool { return !switched[pod] })
	parts := Parts{}
	for _, l := range cables {
		for _, ends := range [][2]End{{l.A, l.B}, {l.B, l.A}} {
			at, far := ends[0], ends[1]
			part := named[at.Enclosure]
			if part == "" && !isSwitch(at) {
				part = named[far.Enclosure]
			}
			if parts[at.Enclosure] == "" {
				parts[at.Enclosure] = cmp.Or(part, Spine)
			}
		}
	}
	for _, l := range cables {
		a, b := parts[l.A.Enclosure], parts[l.B.Enclosure]
		cable := fmt.Sprintf("the cable from %s/%s to %s/%s", l.A.Enclosure, l.A.Port, l.B.Enclosure, l.B.Port)
		switch {
		case a == b:
		case !isSwitch(l.A) || !isSwitch(l.B):
			return nil, fmt.Errorf("fabric: %s leads from %s to %s, and a host is in the part of its switches", cable, a, b)
		case a != Spine && b != Spine:
			return nil, fmt.Errorf("fabric: %s leads from the pod %s to the pod %s, and a trunk is between a pod and the spine",
				cable, a, b)
		}
	}
	return parts, nil
}

// Own is the cables that a part has: those within it, and the trunks, which the part at their other end has too.
func (p Parts) Own(part string, cables []Link) (own []Link) {
	for _, l := range cables {
		if p[l.A.Enclosure] == part || p[l.B.Enclosure] == part {
			own = append(own, l)
		}
	}
	return own
}
