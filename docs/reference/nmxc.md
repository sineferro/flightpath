<!-- Generated from the code by make reference. Do not edit. -->

# NMX-C

The calls of the service `nmx_c.NMX_Controller` that `flightpath nvlink` answers.
[nmx_c.proto](../../internal/nmxc/pb/nmx_c.proto) defines them. A member of a request that is not named here is refused with
`NMX_ST_NOT_SUPPORTED`, but for `context` and `gateway_id`, which say who asks and are passed over.
Each answer has `domain_uuid` and `return_code` in its `server_header`. All other members that are not named here are
always empty.

| Call | What it does | Members of the request that are taken | Members of the answer that are given |
| --- | --- | --- | --- |
| `AddGpusToPartition` | Gives a partition more GPUs of the domain, which are in no other. | `partition_id.partition_id`, `gpu_uid`, `reroute` | `partition_id.partition_id` |
| `CreatePartition` | Makes a partition of GPUs of the domain that are in none. They are named by their fabric ids. | `name`, `gpu_resource_id.gpu_uid`, `attr.multicast_groups_limit` | `partition_id.partition_id` |
| `DeletePartition` | Takes a partition away. It succeeds where there is none of the id, and refuses 0, which names none. | `partition_id.partition_id` | `partition_id.partition_id` |
| `GetComputeNodeInfoList` | Gives the health of every enclosure with a GPU of the domain, how many of these it has, and their partitions. Nothing in the answer names the enclosure. | None | `node_info_list.node_health`, `node_info_list.num_gpus`, `node_info_list.partition_id_list.partition_id` |
| `GetGpuInfoList` | Gives the fabric id, the health and the partition of every GPU with a cable to the primary switch. | `attr` | `gpu_info_list.gpu_health`, `gpu_info_list.gpu_uid`, `gpu_info_list.partition_id.partition_id` |
| `GetPartitionInfoList` | Gives the partitions with their members and health: those of the ids asked for that there are, or all where no id is given. | `partition_id_list.partition_id` | `partition_info_list.attr.multicast_groups_limit`, `partition_info_list.gpu_uid_list`, `partition_info_list.health`, `partition_info_list.name`, `partition_info_list.num_gpus`, `partition_info_list.partition_id.partition_id` |
| `Hello` | Gives the domain's UUID, which is made up once and kept with the partitions, and the version of the interface. A client of another major version is refused. | `major_version`, `minor_version` | `components_ver.key`, `components_ver.value`, `major_version`, `minor_version` |
| `RemoveGpusFromPartition` | Takes GPUs out of a partition. It takes any ids, so that a GPU that is gone can be taken out. | `partition_id.partition_id`, `gpu_uid`, `reroute` | `partition_id.partition_id` |

## Not answered

These have the status `UNIMPLEMENTED`:

- `FactoryReset`
- `GetAdminState`
- `GetComputeNodeCount`
- `GetComputeNodeLocationList`
- `GetConnCount`
- `GetConnInfoCombined`
- `GetConnInfoList`
- `GetDomainProperties`
- `GetDomainStateInfo`
- `GetPartitionCount`
- `GetPartitionIdList`
- `GetStateReport`
- `GetStaticConfig`
- `GetSwitchInfoList`
- `GetSwitchNodeCount`
- `GetSwitchNodeInfoList`
- `GetSwitchNodeLocationList`
- `GetTopologyInfo`
- `SetAdminState`
- `SetStaticConfig`
- `Subscribe`, a stream
