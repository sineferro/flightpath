// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"fmt"
	"math/big"
)

// lanes is the data rate of one lane of each technology in one direction, in Gb/s. "Ethernet 25" is a lane of 25 Gb/s, of
// which 100 Gb/s may have four. docs/math/rates.md has the signal, the code and the source of each.
var lanes = map[string]string{
	"SDR": "2", "DDR": "4", "QDR": "8", "FDR10": "10", "FDR": "150/11", "EDR": "25", "HDR": "50", "NDR": "100", "XDR": "200",
	"Ethernet 10": "10", "Ethernet 25": "25", "Ethernet 50": "50", "Ethernet 100": "100",
}

// LaneRate is what one lane of a technology carries in one direction, in Gb/s, after line coding and forward error
// correction. "40 Gb/s QDR" and "56 Gb/s FDR" are rates on the wire, of which four lanes leave 32 and 600/11.
func LaneRate(technology string) (*big.Rat, error) {
	rate, known := new(big.Rat).SetString(lanes[technology])
	if !known {
		return nil, fmt.Errorf("topology: %w: technology %q", ErrUnknown, technology)
	}
	return rate, nil
}
