// SPDX-License-Identifier: Apache-2.0

package fabric

// Forward is a port of a device's management card as this computer reaches it.
type Forward struct {
	Address  string `json:"address" doc:"Where it is reached, on this computer's loopback."`
	Protocol string `json:"protocol" doc:"'tcp' or 'udp'."`
}
