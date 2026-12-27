// SPDX-License-Identifier: Apache-2.0

package fabric

import "errors"

// Period is what cables with a limit did in a length of time. Two of them can be compared where both have the verdict Kept. That
// gives ratios, and no rate of a real network.
type Period struct {
	Seconds float64
	Spoiled float64 // the part of it in which the computer or flightpath was too slow, by windows of about a second
	Verdict Verdict
	Because []string  // for people, where the verdict is not Kept
	Cables  []Carried // each direction that carried or lost something
	// CannotWait is the cards that lost packets because they cannot be told to wait. What a program gets out of it then depends
	// on how it sends again, so the period is NotKept.
	CannotWait []End
}

// Verdict is whether a Period counts.
type Verdict string

// The verdicts.
const (
	Kept       Verdict = "kept"        // the cables were as fast as their limits, as far as anybody can see
	NotKept    Verdict = "not-kept"    // the computer or flightpath was too slow, or packets were lost or waited in a circle
	CannotTell Verdict = "cannot-tell" // nothing was sent, the period is too short, or the computer does not say how busy it is
)

// Verdicts is every Verdict.
var Verdicts = []Verdict{CannotTell, Kept, NotKept}

// Carried is one direction of a cable in a Period.
type Carried struct {
	From    End
	To      End
	Limit   int64 // bytes a second
	Bytes   int64 // of packets, without what the format of a card adds
	Packets int64
	Share   float64 // of what the limit lets through in that time
	Waited  float64 // the part of the time in which packets stood because the buffer after the cable was full
	Lost    int64   // packets of a card that cannot wait, and those that waited in a circle
}

// ErrNoLimit is of a network whose cables have no limit.
var ErrNoLimit = errors.New("fabric: the network's cables have no limit")
