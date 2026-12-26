// SPDX-License-Identifier: Apache-2.0

// Package nmxc serves the NVLink fabric of a rack as NMX-C, over gRPC. It keeps nothing: the links are the fabric's, the ids of
// GPUs their BMCs', and the partitions a partition.Domain's. Health is worked out from them at each request.
package nmxc

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"regexp"
	"slices"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/partition"
)

// IDs knows the fabric ids of the GPUs of an enclosure, as far as they are read, by the names that the ports have them under.
type IDs interface {
	Of(enclosure string, run fabric.Run) map[string]uint64
}

// Server answers for one NVLink domain: the GPUs with a cable to the primary switch, with all their cables.
type Server struct {
	pb.UnimplementedNMX_ControllerServer
	Fabric     fabric.Source
	Primary    string
	IDs        IDs
	Partitions *partition.Domain
	GPUPort    *regexp.Regexp // the ports that are a GPU's. The first group is the GPU's name
	// Name and Version are of this program, which Hello gives as the one component there is.
	Name, Version string
	Certificates  []tls.Certificate // none for plain text
	Clients       *x509.CertPool    // of those who sign the certificate that a client must have, nil for clients without one
}

// Serve answers at l until ctx ends. Then it closes l and every connection, and no call is under way when it returns.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	group, ctx := held.New(ctx)
	defer group.End()
	// GRPC lets a panic in a call end the program.
	hold := func(ctx context.Context, r any, i *grpc.UnaryServerInfo, handle grpc.UnaryHandler) (answer any, err error) {
		answer, err = nil, errPanic
		group.Do(func() { answer, err = s.powered(ctx, r, i, handle) })
		return answer, err
	}
	options := []grpc.ServerOption{grpc.WaitForHandlers(true), grpc.UnaryInterceptor(hold)}
	if len(s.Certificates) > 0 {
		config := &tls.Config{Certificates: s.Certificates, MinVersion: tls.VersionTLS12}
		if s.Clients != nil {
			config.ClientAuth, config.ClientCAs = tls.RequireAndVerifyClientCert, s.Clients
		}
		options = append(options, grpc.Creds(credentials.NewTLS(config)))
	}
	g := grpc.NewServer(options...)
	pb.RegisterNMX_ControllerServer(g, s)
	defer group.After(ctx, g.Stop)()
	err := g.Serve(mortal{l, ctx, group})
	if errors.Is(err, grpc.ErrServerStopped) && ctx.Err() != nil {
		err = nil // it was stopped before it began
	}
	return cmp.Or(group.Err(), err)
}

// mortal is a listener whose connections end with ctx. A gRPC server waits up to two minutes for one that says nothing.
type mortal struct {
	net.Listener
	ctx   context.Context
	group *held.Group
}

type connection struct {
	net.Conn
	forget func() bool
}

func (l mortal) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return connection{c, l.group.After(l.ctx, func() { c.Close() })}, nil
}

func (c connection) Close() error {
	c.forget()
	return c.Conn.Close()
}

// powered does nothing and answers nothing between the end of the switch's power and that of its connections.
func (s *Server) powered(ctx context.Context, r any, _ *grpc.UnaryServerInfo, handle grpc.UnaryHandler) (any, error) {
	if !s.on() {
		return nil, errPower
	}
	answer, err := handle(ctx, r)
	if !s.on() {
		return nil, errPower
	}
	return answer, err
}

var (
	errPower = status.Error(codes.Unavailable, "the switch has no power")
	errPanic = status.Error(codes.Internal, "the call failed")
)

func (s *Server) on() bool {
	state, _ := s.Fabric.State()
	return state.Enclosures[s.Primary].Powered
}

type gpu struct {
	node, name string
	id         uint64 // 0 for not discovered
	links, up  int
}

// GPUs is the names of the domain's GPUs in a state, by enclosure.
func (s *Server) GPUs(state fabric.State) map[string][]string {
	names := map[string][]string{}
	for _, g := range s.cabled(state) {
		names[g.node] = append(names[g.node], g.name)
	}
	return names
}

func (s *Server) gpus() []gpu {
	state, _ := s.Fabric.State()
	gpus := s.cabled(state)
	for i, g := range gpus {
		gpus[i].id = s.IDs.Of(g.node, state.Enclosures[g.node].Run)[g.name]
	}
	return gpus
}

// cabled is the domain's GPUs without their ids.
func (s *Server) cabled(state fabric.State) []gpu {
	var gpus []gpu
	at, inDomain := map[[2]string]int{}, map[[2]string]bool{}
	for _, l := range state.Links {
		for _, ends := range [][2]fabric.End{{l.A, l.B}, {l.B, l.A}} {
			name := s.GPUPort.FindStringSubmatch(ends[0].Port)
			if name == nil {
				continue
			}
			key := [2]string{ends[0].Enclosure, name[1]}
			i, ok := at[key]
			if !ok {
				i = len(gpus)
				at[key] = i
				gpus = append(gpus, gpu{node: key[0], name: key[1]})
			}
			gpus[i].links++
			if l.Up && !l.Moved() {
				gpus[i].up++
			}
			inDomain[key] = inDomain[key] || ends[1].Enclosure == s.Primary
		}
	}
	return slices.DeleteFunc(gpus, func(g gpu) bool { return !inDomain[[2]string{g.node, g.name}] })
}

func nodes(gpus []gpu) []string {
	var names []string
	for _, g := range gpus {
		if !slices.Contains(names, g.node) {
			names = append(names, g.node)
		}
	}
	return names
}

func (s *Server) header(code pb.StReturnCode) *pb.ServerHeader {
	return &pb.ServerHeader{DomainUuid: s.Partitions.ID(), ReturnCode: code}
}

const (
	success      = pb.StReturnCode_NMX_ST_SUCCESS
	notSupported = pb.StReturnCode_NMX_ST_NOT_SUPPORTED
)

// Hello gives the domain's UUID, which is made up once and kept with the partitions, and the version of the interface. A client
// of another major version is refused.
func (s *Server) Hello(_ context.Context, r *pb.ClientHello) (*pb.ServerHello, error) {
	code := success
	switch {
	case r.GetMajorVersion() != pb.ProtoMsgMajorVersion_PROTO_MSG_MAJOR_VERSION:
		code = pb.StReturnCode_NMX_ST_VERSION_MISMATCH
	case more(r):
		code = notSupported
	}
	return &pb.ServerHello{ServerHeader: s.header(code), ComponentsVer: []*pb.KeyValPair{{Key: s.Name, Value: s.Version}},
		MajorVersion: pb.ProtoMsgMajorVersion_PROTO_MSG_MAJOR_VERSION,
		MinorVersion: pb.ProtoMsgMinorVersion_PROTO_MSG_MINOR_VERSION}, nil
}

// partitionOf is the partition of a GPU, nil for none.
func partitionOf(all []partition.Partition, id uint64) *pb.PartitionId {
	for _, p := range all {
		if slices.Contains(p.Members, partition.GUID(id)) {
			return &pb.PartitionId{PartitionId: p.ID}
		}
	}
	return nil
}

// GetGpuInfoList gives the fabric id, the health and the partition of every GPU with a cable to the primary switch.
func (s *Server) GetGpuInfoList(_ context.Context, r *pb.GetGpuInfoListRequest) (*pb.GetGpuInfoListResponse, error) {
	all := r.GetAttr() == pb.GpuAttr_NMX_GPU_ATTR_UNDEFINED || r.GetAttr() == pb.GpuAttr_NMX_GPU_ATTR_ALL
	if more(r) || !all {
		return &pb.GetGpuInfoListResponse{ServerHeader: s.header(notSupported)}, nil
	}
	out := &pb.GetGpuInfoListResponse{ServerHeader: s.header(success)}
	partitions := s.Partitions.All()
	for _, g := range s.gpus() {
		out.GpuInfoList = append(out.GpuInfoList, &pb.GpuInfo{GpuUid: g.id, GpuHealth: g.health(),
			PartitionId: partitionOf(partitions, g.id)})
	}
	return out, nil
}

// GetComputeNodeInfoList gives the health of every enclosure with a GPU of the domain, how many of these it has, and their
// partitions. Nothing in the answer names the enclosure.
func (s *Server) GetComputeNodeInfoList(_ context.Context, r *pb.GetComputeNodeInfoListRequest) (
	*pb.GetComputeNodeInfoListResponse, error) {
	if more(r) {
		return &pb.GetComputeNodeInfoListResponse{ServerHeader: s.header(notSupported)}, nil
	}
	gpus, partitions := s.gpus(), s.Partitions.All()
	out := &pb.GetComputeNodeInfoListResponse{ServerHeader: s.header(success)}
	for _, node := range nodes(gpus) {
		info := &pb.ComputeNodeInfo{}
		var health []pb.GpuHealth
		for _, g := range gpus {
			if g.node != node {
				continue
			}
			info.NumGpus++
			health = append(health, g.health())
			in := partitionOf(partitions, g.id)
			if in != nil && !slices.ContainsFunc(info.PartitionIdList, func(p *pb.PartitionId) bool {
				return p.PartitionId == in.PartitionId
			}) {
				info.PartitionIdList = append(info.PartitionIdList, in)
			}
		}
		info.NodeHealth = nodeHealth(health)
		out.NodeInfoList = append(out.NodeInfoList, info)
	}
	return out, nil
}

// GetPartitionInfoList gives the partitions with their members and health: those of the ids asked for that there are, or all
// where no id is given.
func (s *Server) GetPartitionInfoList(_ context.Context, r *pb.GetPartitionInfoListRequest) (
	*pb.GetPartitionInfoListResponse, error) {
	if more(r) {
		return &pb.GetPartitionInfoListResponse{ServerHeader: s.header(notSupported)}, nil
	}
	health := map[uint64]pb.GpuHealth{} // a member that is not found is of unknown health
	for _, g := range s.gpus() {
		health[g.id] = g.health()
	}
	out := &pb.GetPartitionInfoListResponse{ServerHeader: s.header(success)}
	for _, p := range s.Partitions.All() {
		if ids := r.GetPartitionIdList(); len(ids) > 0 &&
			!slices.ContainsFunc(ids, func(id *pb.PartitionId) bool { return id.GetPartitionId() == p.ID }) {
			continue
		}
		var uids []uint64
		var members []pb.GpuHealth
		for _, g := range p.Members {
			uids = append(uids, uint64(g))
			members = append(members, health[uint64(g)])
		}
		out.PartitionInfoList = append(out.PartitionInfoList, &pb.PartitionInfo{PartitionId: &pb.PartitionId{PartitionId: p.ID},
			Name: p.Name, NumGpus: uint32(len(uids)), //nolint:gosec // as many as a rack has
			GpuUidList: uids, Health: partitionHealth(members),
			Attr: &pb.PartitionAttr{MulticastGroupsLimit: p.Groups}})
	}
	return out, nil
}

// CreatePartition makes a partition of GPUs of the domain that are in none. They are named by their fabric ids.
func (s *Server) CreatePartition(ctx context.Context, r *pb.CreatePartitionRequest) (*pb.CreatePartitionResponse, error) {
	var ids []uint64
	for _, g := range r.GetGpuResourceId() {
		ids = append(ids, g.GetGpuUid())
	}
	var id *pb.PartitionId
	code := s.change(r, func() error {
		made, err := s.Partitions.Create(ctx, r.GetName(), guids(ids), r.GetAttr().GetMulticastGroupsLimit())
		if err == nil {
			id = &pb.PartitionId{PartitionId: made}
		}
		return err
	}, s.known(ids))
	return &pb.CreatePartitionResponse{ServerHeader: s.header(code), PartitionId: id}, nil
}

// DeletePartition takes a partition away. It succeeds where there is none of the id, and refuses 0, which names none.
func (s *Server) DeletePartition(ctx context.Context, r *pb.DeletePartitionRequest) (*pb.DeletePartitionResponse, error) {
	code := s.change(r, func() error { return s.Partitions.Delete(ctx, r.GetPartitionId().GetPartitionId()) },
		named(r))
	return &pb.DeletePartitionResponse{ServerHeader: s.header(code), PartitionId: r.GetPartitionId()}, nil
}

// AddGpusToPartition gives a partition more GPUs of the domain, which are in no other.
func (s *Server) AddGpusToPartition(ctx context.Context, r *pb.UpdatePartitionRequest) (*pb.UpdatePartitionResponse, error) {
	code := s.change(r, func() error { return s.Partitions.Add(ctx, r.GetPartitionId().GetPartitionId(), guids(r.GetGpuUid())) },
		named(r) && s.known(r.GetGpuUid()))
	return &pb.UpdatePartitionResponse{ServerHeader: s.header(code), PartitionId: r.GetPartitionId()}, nil
}

// RemoveGpusFromPartition takes GPUs out of a partition. It takes any ids, so that a GPU that is gone can be taken out.
func (s *Server) RemoveGpusFromPartition(ctx context.Context, r *pb.UpdatePartitionRequest) (*pb.UpdatePartitionResponse, error) {
	code := s.change(r, func() error {
		return s.Partitions.Remove(ctx, r.GetPartitionId().GetPartitionId(), guids(r.GetGpuUid()))
	}, named(r))
	return &pb.UpdatePartitionResponse{ServerHeader: s.header(code), PartitionId: r.GetPartitionId()}, nil
}

func guids(ids []uint64) []partition.GUID {
	var all []partition.GUID
	for _, id := range ids {
		all = append(all, partition.GUID(id))
	}
	return all
}

// named says whether a request names a partition by its id. No partition has 0.
func named(r interface{ GetPartitionId() *pb.PartitionId }) bool {
	return r.GetPartitionId().GetPartitionId() != 0
}

// known says whether every id is of a GPU that is discovered.
func (s *Server) known(ids []uint64) bool {
	gpus := s.gpus()
	return !slices.ContainsFunc(ids, func(id uint64) bool {
		return id == 0 || !slices.ContainsFunc(gpus, func(g gpu) bool { return g.id == id })
	})
}

func (s *Server) change(r proto.Message, do func() error, found bool) pb.StReturnCode {
	if more(r) {
		return notSupported
	}
	if !found {
		return pb.StReturnCode_NMX_ST_BADPARAM
	}
	switch err := do(); {
	case err == nil:
		return success
	case errors.Is(err, partition.ErrName):
		return pb.StReturnCode_NMX_ST_PARTITION_NAME_IN_USE
	case errors.Is(err, partition.ErrMember):
		return pb.StReturnCode_NMX_ST_RESOURCE_IN_USE
	case errors.Is(err, partition.ErrGroups):
		return pb.StReturnCode_NMX_ST_RESOURCE_EXHAUSTED
	case errors.Is(err, partition.ErrUnknown):
		return pb.StReturnCode_NMX_ST_PARTITION_ID_NOT_IN_USE
	}
	return pb.StReturnCode_NMX_ST_NMX_CONTROLLER_DB_ERROR
}

// acted are the members of requests that are acted on, but for those that say who asks. To reroute asks for nothing, as there are
// no routes.
var acted = map[protoreflect.FullName]bool{
	"nmx_c.ClientHello.major_version":                     true,
	"nmx_c.ClientHello.minor_version":                     true,
	"nmx_c.GetGpuInfoListRequest.attr":                    true,
	"nmx_c.GetPartitionInfoListRequest.partition_id_list": true,
	"nmx_c.PartitionId.partition_id":                      true,
	"nmx_c.CreatePartitionRequest.name":                   true,
	"nmx_c.CreatePartitionRequest.gpu_resource_id":        true,
	"nmx_c.CreatePartitionRequest.attr":                   true,
	"nmx_c.GpuResourceId.gpu_uid":                         true,
	"nmx_c.PartitionAttr.multicast_groups_limit":          true,
	"nmx_c.DeletePartitionRequest.partition_id":           true,
	"nmx_c.UpdatePartitionRequest.partition_id":           true,
	"nmx_c.UpdatePartitionRequest.gpu_uid":                true,
	"nmx_c.UpdatePartitionRequest.reroute":                true,
}

// more says whether a request has a member, at any depth, that is not acted on. To pass over a filter or another way to name a
// partition would do something else than was asked.
func more(m proto.Message) bool { return moreIn(m.ProtoReflect()) }

func moreIn(m protoreflect.Message) bool {
	found := len(m.GetUnknown()) > 0
	m.Range(func(f protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case f.Name() != "context" && f.Name() != "gateway_id" && !acted[f.FullName()]:
			found = true
		case f.Message() == nil:
		case f.IsList():
			for i := range v.List().Len() {
				found = found || moreIn(v.List().Get(i).Message())
			}
		default:
			found = found || moreIn(v.Message())
		}
		return !found
	})
	return found
}
