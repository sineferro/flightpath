// SPDX-License-Identifier: Apache-2.0

package fabric

import "errors"

// Fault is what is wrong in a network and not in a cable, as somebody made it. A repeat of one changes nothing.
type Fault struct {
	Kind Kind   `json:"kind"`
	Of   string `json:"of,omitempty"` // which one, where a network has more than one of the kind
}

// Kind is a sort of Fault.
type Kind string

// Each has the networks that know it.
const (
	// ManagerCrash is a subnet manager that ended and is not started again until it is mended. InfiniBand.
	ManagerCrash Kind = "manager-crash"
	// ManagerHang is one that is there and does nothing. Mended, it goes on with what it had. InfiniBand.
	ManagerHang Kind = "manager-hang"
	// PartitionLost is a partition, of a P_Key as 0x0007, that the subnet manager does not know, while whoever manages the
	// partitions still has it. InfiniBand.
	PartitionLost Kind = "partition-lost"
	// SwitchStop is a switch that passes nothing on. Its ports stay up and it still speaks LLDP, so its neighbours go on
	// sending by it. Of is its enclosure. Ethernet.
	SwitchStop Kind = "switch-stop"
	// APIDown is an API that nobody listens at although its enclosure has power: UFM's of InfiniBand, NMX-C of NVLink.
	APIDown Kind = "api-down"
)

// Kinds is every Kind.
var Kinds = []Kind{APIDown, ManagerCrash, ManagerHang, PartitionLost, SwitchStop}

// Why a fault is refused. Nothing was changed then.
var (
	ErrKind        = errors.New("fabric: the network has no fault of this kind")
	ErrNoManager   = errors.New("fabric: the subnet manager is not running")
	ErrNoPartition = errors.New("fabric: the network has no partition of this P_Key")
	ErrNoSwitch    = errors.New("fabric: the network has no switch of this name with power")
	ErrNoAPI       = errors.New("fabric: the network serves no API, or its enclosure has no power")
)
