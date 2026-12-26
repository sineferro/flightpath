// SPDX-License-Identifier: Apache-2.0

package nmxc

import (
	"slices"

	"github.com/sineferro/flightpath/internal/nmxc/pb"
)

// Which loss makes which health is assumed. The protocol says of some states what they are of: a node is degraded where some of
// its GPUs have no NVLink, and it has no state for one whose GPUs have lost some links and none all of them. That one is
// degraded here too.

func (g gpu) health() pb.GpuHealth {
	switch {
	case g.id == 0:
		return pb.GpuHealth_NMX_GPU_HEALTH_UNKNOWN
	case g.up == g.links:
		return pb.GpuHealth_NMX_GPU_HEALTH_HEALTHY
	case g.up == 0:
		return pb.GpuHealth_NMX_GPU_HEALTH_NO_NVLINK
	}
	return pb.GpuHealth_NMX_GPU_HEALTH_DEGRADED
}

func nodeHealth(gpus []pb.GpuHealth) pb.ComputeNodeHealth {
	switch {
	case slices.Contains(gpus, pb.GpuHealth_NMX_GPU_HEALTH_UNKNOWN):
		return pb.ComputeNodeHealth_NMX_COMPUTE_NODE_HEALTH_UNKNOWN
	case all(gpus, pb.GpuHealth_NMX_GPU_HEALTH_HEALTHY):
		return pb.ComputeNodeHealth_NMX_COMPUTE_NODE_HEALTH_HEALTHY
	case all(gpus, pb.GpuHealth_NMX_GPU_HEALTH_NO_NVLINK):
		return pb.ComputeNodeHealth_NMX_COMPUTE_NODE_HEALTH_UNHEALTHY
	}
	return pb.ComputeNodeHealth_NMX_COMPUTE_NODE_HEALTH_DEGRADED
}

// partitionHealth of no GPUs is healthy.
func partitionHealth(gpus []pb.GpuHealth) pb.PartitionHealth {
	switch {
	case slices.Contains(gpus, pb.GpuHealth_NMX_GPU_HEALTH_UNKNOWN):
		return pb.PartitionHealth_NMX_PARTITION_HEALTH_UNKNOWN
	case all(gpus, pb.GpuHealth_NMX_GPU_HEALTH_HEALTHY):
		return pb.PartitionHealth_NMX_PARTITION_HEALTH_HEALTHY
	case all(gpus, pb.GpuHealth_NMX_GPU_HEALTH_NO_NVLINK):
		return pb.PartitionHealth_NMX_PARTITION_HEALTH_UNHEALTHY
	case slices.Contains(gpus, pb.GpuHealth_NMX_GPU_HEALTH_NO_NVLINK):
		return pb.PartitionHealth_NMX_PARTITION_HEALTH_DEGRADED
	}
	return pb.PartitionHealth_NMX_PARTITION_HEALTH_DEGRADED_BANDWIDTH
}

func all(gpus []pb.GpuHealth, health pb.GpuHealth) bool {
	return !slices.ContainsFunc(gpus, func(h pb.GpuHealth) bool { return h != health })
}
