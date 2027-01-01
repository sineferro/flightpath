// SPDX-License-Identifier: Apache-2.0

package nmxc

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

// rack is two trays of two GPUs, each GPU with a cable to either of two switches, and a tray of another domain.
type rack struct {
	fabric.State
	unread string
}

func newRack() *rack {
	r := &rack{State: fabric.State{Enclosures: map[string]fabric.Enclosure{}}}
	link := func(tray, sw string, gpu, port int) {
		a := fabric.End{Enclosure: tray, Port: fmt.Sprintf("gpu%d-nvlink%d", gpu, port)}
		b := fabric.End{Enclosure: sw, Port: fmt.Sprintf("p%d", len(r.Links))}
		if port > 0 {
			a, b = b, a // a cable may be written from either end
		}
		r.Links = append(r.Links, fabric.Link{A: a, B: b, Up: true})
	}
	for gpu := range 2 {
		for port, sw := range []string{"sw-1", "sw-2"} {
			link("tray-1", sw, gpu, port)
			link("tray-2", sw, gpu, port)
			link("tray-3", "sw-3", gpu, port)
		}
	}
	r.Links = append(r.Links, fabric.Link{A: fabric.End{Enclosure: "tray-1", Port: "eth0"},
		B: fabric.End{Enclosure: "sw-1", Port: "eth0"}})
	for i, name := range []string{"tray-1", "tray-2", "tray-3", "sw-1", "sw-2", "sw-3"} {
		r.Enclosures[name] = fabric.Enclosure{Powered: true, Run: fabric.Run{Incarnation: i + 1}}
	}
	return r
}

// cut takes down the cables of a tray's GPU, all or those at one switch.
func (r *rack) cut(tray string, gpu int, sw string) {
	prefix := fmt.Sprintf("gpu%d-", gpu)
	for i, l := range r.Links {
		at, far := l.A, l.B
		if at.Enclosure != tray {
			at, far = far, at
		}
		if at.Enclosure == tray && at.Port[:min(len(prefix), len(at.Port))] == prefix && (sw == "" || far.Enclosure == sw) {
			r.Links[i].Up = false
		}
	}
}

type source struct{ *rack }

func (s source) State() (fabric.State, <-chan struct{}) { return s.rack.State, nil }

// Of gives tray-1's GPUs the ids 10 and 11, and so on, by the run so that it must be the right one.
func (s source) Of(enclosure string, run fabric.Run) map[string]uint64 {
	if enclosure == s.unread {
		return nil
	}
	base := uint64(run.Incarnation) * 10 //nolint:gosec // it is small
	return map[string]uint64{"0": base, "1": base + 1}
}

func dial(t *testing.T, r *rack, groups uint32) (pb.NMX_ControllerClient, *Server, string) {
	path := filepath.Join(t.TempDir(), "p.json")
	store, err := partition.OpenDomain(path, "nvlink/sw-1", groups)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	s := &Server{Fabric: source{r}, Primary: "sw-1", IDs: source{r}, Partitions: store,
		GPUPort: regexp.MustCompile(`^gpu(\d+)-nvlink\d+$`), Name: "it", Version: "v7"}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan error)
	go func() { over <- s.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		if err := await.Within(t, over, "its end"); err != nil {
			t.Error(err)
		}
	})
	c, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return pb.NewNMX_ControllerClient(c), s, path
}

const (
	unknown  = pb.GpuHealth_NMX_GPU_HEALTH_UNKNOWN
	healthy  = pb.GpuHealth_NMX_GPU_HEALTH_HEALTHY
	degraded = pb.GpuHealth_NMX_GPU_HEALTH_DEGRADED
	noNVLink = pb.GpuHealth_NMX_GPU_HEALTH_NO_NVLINK
)

func TestHealthFollowsTheLinks(t *testing.T) {
	const (
		nodeUnknown = iota
		nodeHealthy
		nodeDegraded
		nodeUnhealthy
	)
	const (
		partUnknown = iota
		partHealthy
		partBandwidth
		partDegraded
		partUnhealthy
	)
	for _, c := range []struct {
		name  string
		do    func(*rack)
		gpus  []pb.GpuHealth // of tray-1, then of tray-2
		nodes []pb.ComputeNodeHealth
		part  pb.PartitionHealth // of a partition of tray-1's GPUs
	}{
		{"all up", func(*rack) {}, []pb.GpuHealth{healthy, healthy, healthy, healthy},
			[]pb.ComputeNodeHealth{nodeHealthy, nodeHealthy}, partHealthy},
		{"a cable at another switch", func(r *rack) { r.cut("tray-1", 0, "sw-2") },
			[]pb.GpuHealth{degraded, healthy, healthy, healthy},
			[]pb.ComputeNodeHealth{nodeDegraded, nodeHealthy}, partBandwidth},
		{"a cable in another port", func(r *rack) { r.Links[0].To = fabric.End{Enclosure: "sw-1", Port: "p99"} },
			[]pb.GpuHealth{degraded, healthy, healthy, healthy},
			[]pb.ComputeNodeHealth{nodeDegraded, nodeHealthy}, partBandwidth},
		{"all of a GPU", func(r *rack) { r.cut("tray-1", 1, "") }, []pb.GpuHealth{healthy, noNVLink, healthy, healthy},
			[]pb.ComputeNodeHealth{nodeDegraded, nodeHealthy}, partDegraded},
		{"all of a tray", func(r *rack) { r.cut("tray-1", 0, ""); r.cut("tray-1", 1, "") },
			[]pb.GpuHealth{noNVLink, noNVLink, healthy, healthy},
			[]pb.ComputeNodeHealth{nodeUnhealthy, nodeHealthy}, partUnhealthy},
		{"ids that are not read", func(r *rack) { r.unread = "tray-1"; r.cut("tray-2", 0, "") },
			[]pb.GpuHealth{unknown, unknown, noNVLink, healthy}, []pb.ComputeNodeHealth{nodeUnknown, nodeDegraded}, partUnknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRack()
			client, s, _ := dial(t, r, 0)
			if _, err := s.Partitions.Create(t.Context(), "p", []partition.GUID{10, 11}, 0); err != nil {
				t.Fatal(err)
			}
			c.do(r)
			gpus, err := client.GetGpuInfoList(t.Context(),
				&pb.GetGpuInfoListRequest{Context: &pb.Context{}, Attr: 1, GatewayId: "g"})
			if err != nil {
				t.Fatal(err)
			}
			nodes, err := client.GetComputeNodeInfoList(t.Context(), &pb.GetComputeNodeInfoListRequest{})
			if err != nil {
				t.Fatal(err)
			}
			parts, err := client.GetPartitionInfoList(t.Context(), &pb.GetPartitionInfoListRequest{})
			if err != nil {
				t.Fatal(err)
			}
			health := map[uint64][]pb.GpuHealth{}
			for _, g := range gpus.GpuInfoList {
				health[g.GpuUid] = append(health[g.GpuUid], g.GpuHealth)
			}
			want := map[uint64][]pb.GpuHealth{}
			for i, id := range []uint64{10, 11, 20, 21} {
				if c.gpus[i] == unknown {
					id = 0
				}
				want[id] = append(want[id], c.gpus[i])
			}
			var had []pb.ComputeNodeHealth
			for _, n := range nodes.NodeInfoList {
				had = append(had, n.NodeHealth)
			}
			if !reflect.DeepEqual(health, want) || !slices.Equal(had, c.nodes) || parts.PartitionInfoList[0].Health != c.part {
				t.Errorf("%v, %v, %v", gpus, nodes, parts)
			}
			if gpus.ServerHeader.ReturnCode != success || nodes.ServerHeader.ReturnCode != success {
				t.Error("without success")
			}
		})
	}
}

// another is a member that the protocol does not have.
var another = protowire.AppendVarint(protowire.AppendTag(nil, 99, protowire.VarintType), 1)

func TestHello(t *testing.T) {
	client, s, _ := dial(t, newRack(), 0)
	more := &pb.ClientHello{MajorVersion: 2}
	more.ProtoReflect().SetUnknown(another)
	for _, c := range []struct {
		hello *pb.ClientHello
		code  pb.StReturnCode
	}{
		{&pb.ClientHello{GatewayId: "g", MajorVersion: 2, MinorVersion: 19}, success},
		{&pb.ClientHello{MajorVersion: 1, MinorVersion: 20}, pb.StReturnCode_NMX_ST_VERSION_MISMATCH},
		{more, notSupported},
	} {
		h, err := client.Hello(t.Context(), c.hello)
		if err != nil {
			t.Fatal(err)
		}
		if h.ServerHeader.ReturnCode != c.code || h.ServerHeader.DomainUuid != s.Partitions.ID() || h.MajorVersion != 2 ||
			h.MinorVersion != 20 || h.ComponentsVer[0].Key != "it" || h.ComponentsVer[0].Value != "v7" {
			t.Errorf("%v: %v", c.hello, h)
		}
	}
}

func uids(ids ...uint64) []*pb.GpuResourceId {
	var all []*pb.GpuResourceId
	for _, id := range ids {
		all = append(all, &pb.GpuResourceId{ResourceId: &pb.GpuResourceId_GpuUid{GpuUid: id}})
	}
	return all
}

func TestPartitions(t *testing.T) {
	client, _, path := dial(t, newRack(), 16)
	ctx := standin.Context(t)
	made := map[string]uint32{}
	create := func(name string, groups uint32, ids ...uint64) pb.StReturnCode {
		r, err := client.CreatePartition(ctx, &pb.CreatePartitionRequest{Name: name, GpuResourceId: uids(ids...),
			Attr: &pb.PartitionAttr{MulticastGroupsLimit: groups}})
		if err != nil {
			t.Fatal(err)
		}
		if r.ServerHeader.ReturnCode == success {
			made[name] = r.PartitionId.GetPartitionId()
		} else if r.PartitionId != nil {
			t.Errorf("%q was not made, and has the id %v", name, r.PartitionId)
		}
		return r.ServerHeader.ReturnCode
	}
	type call = func(context.Context, *pb.UpdatePartitionRequest, ...grpc.CallOption) (*pb.UpdatePartitionResponse, error)
	update := func(does call, id uint32, ids ...uint64) pb.StReturnCode {
		r, err := does(ctx, &pb.UpdatePartitionRequest{PartitionId: &pb.PartitionId{PartitionId: id}, GpuUid: ids, Reroute: true})
		if err != nil || r.PartitionId.GetPartitionId() != id {
			t.Fatal(r, err)
		}
		return r.ServerHeader.ReturnCode
	}
	remove := func(id uint32) pb.StReturnCode {
		r, err := client.DeletePartition(ctx, &pb.DeletePartitionRequest{PartitionId: &pb.PartitionId{PartitionId: id}})
		if err != nil || r.PartitionId.GetPartitionId() != id {
			t.Fatal(r, err)
		}
		return r.ServerHeader.ReturnCode
	}
	list := func(ids ...uint32) string {
		r := &pb.GetPartitionInfoListRequest{}
		for _, id := range ids {
			r.PartitionIdList = append(r.PartitionIdList, &pb.PartitionId{PartitionId: id})
		}
		l, err := client.GetPartitionInfoList(ctx, r)
		if err != nil || l.ServerHeader.ReturnCode != success {
			t.Fatal(l, err)
		}
		text := ""
		for _, p := range l.PartitionInfoList {
			text += fmt.Sprintf("%d %s %v %d;", p.PartitionId.PartitionId, p.Name, p.GpuUidList, p.Attr.MulticastGroupsLimit)
		}
		return text
	}
	for _, c := range []struct {
		name      string
		has, want pb.StReturnCode
	}{
		{"create", create("a", 10, 10, 20), success},
		{"create with too many groups", create("b", 7, 11), pb.StReturnCode_NMX_ST_RESOURCE_EXHAUSTED},
		{"create with none", create("b", 0, 11), success},
		{"a name twice", create("a", 0, 21), pb.StReturnCode_NMX_ST_PARTITION_NAME_IN_USE},
		{"a GPU twice", create("c", 0, 21, 10), pb.StReturnCode_NMX_ST_RESOURCE_IN_USE},
		{"a GPU of another domain", create("c", 0, 30), pb.StReturnCode_NMX_ST_BADPARAM},
		{"no GPU's id", create("c", 0, 0), pb.StReturnCode_NMX_ST_BADPARAM},
		{"add", update(client.AddGpusToPartition, 2, 21), success},
		{"add a GPU of another domain", update(client.AddGpusToPartition, 2, 30), pb.StReturnCode_NMX_ST_BADPARAM},
		{"add to no partition", update(client.AddGpusToPartition, 9, 21), pb.StReturnCode_NMX_ST_PARTITION_ID_NOT_IN_USE},
		{"add to a partition that is not named", update(client.AddGpusToPartition, 0, 20), pb.StReturnCode_NMX_ST_BADPARAM},
		{"remove from one that is not named", update(client.RemoveGpusFromPartition, 0, 20), pb.StReturnCode_NMX_ST_BADPARAM},
		{"delete one that is not named", remove(0), pb.StReturnCode_NMX_ST_BADPARAM},
		{"remove", update(client.RemoveGpusFromPartition, 1, 10, 30), success},
		{"remove from no partition", update(client.RemoveGpusFromPartition, 9), pb.StReturnCode_NMX_ST_PARTITION_ID_NOT_IN_USE},
	} {
		if c.has != c.want {
			t.Errorf("%s: %v, not %v", c.name, c.has, c.want)
		}
	}
	if want := map[string]uint32{"a": 1, "b": 2}; !reflect.DeepEqual(made, want) {
		t.Errorf("%v, not %v", made, want)
	}
	if got := list(); got != "1 a [20] 10;2 b [11 21] 0;" {
		t.Error(got)
	}
	if got := list(2, 9); got != "2 b [11 21] 0;" {
		t.Error(got)
	}
	if one, again := remove(1), remove(1); one != success || again != success || list() != "2 b [11 21] 0;" {
		t.Error(one, again, list())
	}
	if err := errors.Join(os.Remove(path), os.Mkdir(path, 0o700)); err != nil {
		t.Fatal(err)
	}
	if got := remove(2); got != pb.StReturnCode_NMX_ST_NMX_CONTROLLER_DB_ERROR {
		t.Error(got)
	}
}

// A GPU whose id is not read is in the list with the id 0, which names none.
func TestAnswersAgreeOnWhoIsInAPartition(t *testing.T) {
	r := newRack()
	client, _, _ := dial(t, r, 0)
	ctx := t.Context()
	must(client.CreatePartition(ctx, &pb.CreatePartitionRequest{Name: "a", GpuResourceId: uids(10, 11, 20)}))(t)
	must(client.CreatePartition(ctx, &pb.CreatePartitionRequest{Name: "b", GpuResourceId: uids(21)}))(t)
	told := func() string {
		parts := must(client.GetPartitionInfoList(ctx, &pb.GetPartitionInfoListRequest{}))(t)
		gpus := must(client.GetGpuInfoList(ctx, &pb.GetGpuInfoListRequest{}))(t)
		nodes := must(client.GetComputeNodeInfoList(ctx, &pb.GetComputeNodeInfoListRequest{}))(t)
		text := ""
		for _, p := range parts.PartitionInfoList {
			text += fmt.Sprintf("%d has %d;", p.PartitionId.PartitionId, p.NumGpus)
		}
		for _, g := range gpus.GpuInfoList {
			text += fmt.Sprintf(" %d in %d", g.GpuUid, g.PartitionId.GetPartitionId())
		}
		for _, n := range nodes.NodeInfoList {
			text += fmt.Sprintf("; %d in", n.NumGpus)
			for _, p := range n.PartitionIdList {
				text += fmt.Sprintf(" %d", p.PartitionId)
			}
		}
		return text
	}
	if got, want := told(), "1 has 3;2 has 1; 10 in 1 20 in 1 11 in 1 21 in 2; 2 in 1; 2 in 1 2"; got != want {
		t.Errorf("%q, not %q", got, want)
	}
	r.unread = "tray-2"
	if got, want := told(), "1 has 3;2 has 1; 10 in 1 0 in 0 11 in 1 0 in 0; 2 in 1; 2 in"; got != want {
		t.Errorf("with ids that are not read: %q, not %q", got, want)
	}
}

func TestTheIDOfAGPUThatIsNotDiscovered(t *testing.T) {
	r := newRack()
	client, s, _ := dial(t, r, 0)
	r.unread = "tray-1"
	made, err := client.CreatePartition(t.Context(), &pb.CreatePartitionRequest{GpuResourceId: uids(0)})
	if err != nil || made.ServerHeader.ReturnCode != pb.StReturnCode_NMX_ST_BADPARAM || len(s.Partitions.All()) > 0 {
		t.Error(made, err, s.Partitions.All())
	}
}

func TestAMemberThatIsNotKnownIsRefused(t *testing.T) {
	client, s, _ := dial(t, newRack(), 0)
	if _, err := s.Partitions.Create(t.Context(), "a", []partition.GUID{10}, 0); err != nil {
		t.Fatal(err)
	}
	ctx := standin.Context(t)
	gpus, nodes, parts := &pb.GetGpuInfoListRequest{}, &pb.GetComputeNodeInfoListRequest{}, &pb.GetPartitionInfoListRequest{}
	gpus.ProtoReflect().SetUnknown(another)
	nodes.ProtoReflect().SetUnknown(another)
	parts.ProtoReflect().SetUnknown(another)
	inList := &pb.CreatePartitionRequest{Name: "b", GpuResourceId: append(uids(11), &pb.GpuResourceId{})}
	inList.GpuResourceId[1].ProtoReflect().SetUnknown(another)
	inMember := &pb.DeletePartitionRequest{PartitionId: &pb.PartitionId{PartitionId: 1}}
	inMember.PartitionId.ProtoReflect().SetUnknown(another)

	g, err1 := client.GetGpuInfoList(ctx, gpus)
	n, err2 := client.GetComputeNodeInfoList(ctx, nodes)
	p, err3 := client.GetPartitionInfoList(ctx, parts)
	c, err4 := client.CreatePartition(ctx, inList)
	d, err5 := client.DeletePartition(ctx, inMember)
	for i, err := range []error{err1, err2, err3, err4, err5} {
		if err != nil {
			t.Fatal(i, err)
		}
	}
	for i, h := range []*pb.ServerHeader{g.ServerHeader, n.ServerHeader, p.ServerHeader, c.ServerHeader, d.ServerHeader} {
		if h.ReturnCode != notSupported {
			t.Error(i, h)
		}
	}
	if all := s.Partitions.All(); len(all) != 1 || all[0].Name != "a" {
		t.Error(all)
	}
}

func must[T any](answer T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return answer
	}
}

func TestWhoAsksIsPassedOver(t *testing.T) {
	client, _, _ := dial(t, newRack(), 0)
	ctx, who, as := standin.Context(t), &pb.Context{Context: "c"}, "g"
	one := &pb.PartitionId{PartitionId: 1}
	for i, answer := range []interface{ GetServerHeader() *pb.ServerHeader }{
		must(client.GetGpuInfoList(ctx, &pb.GetGpuInfoListRequest{Context: who, GatewayId: as}))(t),
		must(client.GetComputeNodeInfoList(ctx, &pb.GetComputeNodeInfoListRequest{Context: who, GatewayId: as}))(t),
		must(client.GetPartitionInfoList(ctx, &pb.GetPartitionInfoListRequest{Context: who, GatewayId: as}))(t),
		must(client.CreatePartition(ctx, &pb.CreatePartitionRequest{Context: who, GatewayId: as, GpuResourceId: uids(10)}))(t),
		must(client.AddGpusToPartition(ctx, &pb.UpdatePartitionRequest{Context: who, GatewayId: as, PartitionId: one}))(t),
		must(client.DeletePartition(ctx, &pb.DeletePartitionRequest{Context: who, GatewayId: as, PartitionId: one}))(t),
	} {
		if code := answer.GetServerHeader().GetReturnCode(); code != success {
			t.Error(i, code)
		}
	}
}

func TestAMemberThatIsNotActedOnIsRefused(t *testing.T) {
	client, s, _ := dial(t, newRack(), 0)
	if _, err := s.Partitions.Create(t.Context(), "a", []partition.GUID{10}, 0); err != nil {
		t.Fatal(err)
	}
	a, here := &pb.PartitionId{PartitionId: 1}, &pb.Location{SlotId: 1}
	at := &pb.GpuResourceId{ResourceId: &pb.GpuResourceId_GpuLocation{GpuLocation: &pb.GpuLocation{Loc: here}}}
	for _, r := range []proto.Message{
		&pb.GetGpuInfoListRequest{Attr: 2},
		&pb.GetGpuInfoListRequest{Attr: 3},
		&pb.GetGpuInfoListRequest{Attr: -1},
		&pb.GetGpuInfoListRequest{NumGpus: 1},
		&pb.GetGpuInfoListRequest{Loc: here},
		&pb.GetGpuInfoListRequest{PartitionId: a},
		&pb.GetGpuInfoListRequest{GpuHealth: healthy},
		&pb.GetComputeNodeInfoListRequest{LocList: []*pb.Location{here}},
		&pb.GetPartitionInfoListRequest{PartitionNameList: []string{"a"}},
		&pb.CreatePartitionRequest{Name: "b", GpuResourceId: append(uids(11), at)},
		&pb.CreatePartitionRequest{Name: "b", GpuResourceId: uids(11), PartitionId: &pb.PartitionId{PartitionId: 7}},
		&pb.CreatePartitionRequest{Name: "b", GpuResourceId: uids(11), Attr: &pb.PartitionAttr{ResiliencyMode: 1}},
		&pb.DeletePartitionRequest{Name: "a"},
		&pb.UpdatePartitionRequest{Name: "a", GpuUid: []uint64{11}},
		&pb.UpdatePartitionRequest{PartitionId: a, LocationList: []*pb.GpuLocation{{Loc: here}}},
	} {
		var answers []interface{ GetServerHeader() *pb.ServerHeader }
		switch r := r.(type) {
		case *pb.GetGpuInfoListRequest:
			answers = append(answers, must(client.GetGpuInfoList(t.Context(), r))(t))
		case *pb.GetComputeNodeInfoListRequest:
			answers = append(answers, must(client.GetComputeNodeInfoList(t.Context(), r))(t))
		case *pb.GetPartitionInfoListRequest:
			answers = append(answers, must(client.GetPartitionInfoList(t.Context(), r))(t))
		case *pb.CreatePartitionRequest:
			answers = append(answers, must(client.CreatePartition(t.Context(), r))(t))
		case *pb.DeletePartitionRequest:
			answers = append(answers, must(client.DeletePartition(t.Context(), r))(t))
		case *pb.UpdatePartitionRequest:
			answers = append(answers, must(client.AddGpusToPartition(t.Context(), r))(t),
				must(client.RemoveGpusFromPartition(t.Context(), r))(t))
		}
		for _, answer := range answers {
			if code := answer.GetServerHeader().GetReturnCode(); code != notSupported {
				t.Errorf("%T %v: %v", r, r, code)
			}
		}
	}
	if all := s.Partitions.All(); len(all) != 1 || all[0].Name != "a" || !slices.Equal(all[0].Members, []partition.GUID{10}) {
		t.Error(all)
	}
}

func TestNothingIsDoneWithoutPower(t *testing.T) {
	r := newRack()
	client, s, _ := dial(t, r, 0)
	r.Enclosures["sw-1"] = fabric.Enclosure{}
	_, err := client.CreatePartition(t.Context(), &pb.CreatePartitionRequest{GpuResourceId: uids(10)})
	if status.Code(err) != codes.Unavailable || len(s.Partitions.All()) != 0 {
		t.Error(err, s.Partitions.All())
	}
}

// Power that goes while a call is under way has it unanswered, also before its connection ends.
func TestAnAnswerNeedsPower(t *testing.T) {
	r := newRack()
	s := &Server{Fabric: source{r}, Primary: "sw-1"}
	handle := func(context.Context, any) (any, error) { return "done", nil }
	if answer, err := s.powered(t.Context(), nil, nil, handle); answer != "done" || err != nil {
		t.Error(answer, err)
	}
	answer, err := s.powered(t.Context(), nil, nil, func(ctx context.Context, r any) (any, error) {
		s.Primary = "nowhere"
		return handle(ctx, r)
	})
	if answer != nil || status.Code(err) != codes.Unavailable {
		t.Errorf("after the power went it answers %v, %v", answer, err)
	}
}

// A client that says nothing holds up no end, with TLS or without.
func TestServeEndsWithSilentClients(t *testing.T) {
	for _, secured := range []*tls.Config{nil, {Certificates: []tls.Certificate{{}}, MinVersion: tls.VersionTLS12}} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		accepted, over := make(chan struct{}, 1), make(chan error, 1)
		go func() {
			over <- (&Server{TLS: secured}).Serve(ctx, telling{l, accepted})
		}()
		c, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		await.Within(t, accepted, "the connection")
		cancel()
		if err := await.Within(t, over, "its end"); err != nil {
			t.Error(err)
		}
	}
}

// telling is a listener that tells of each connection.
type telling struct {
	net.Listener
	accepted chan struct{}
}

func (l telling) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.accepted <- struct{}{}
	}
	return c, err
}

// closing is a listener that nobody dials.
type closing struct {
	net.Listener
	closed chan struct{}
	once   sync.Once
}

func (c *closing) Accept() (net.Conn, error) { <-c.closed; return nil, net.ErrClosed }
func (c *closing) Close() error              { c.once.Do(func() { close(c.closed) }); return nil }
func (c *closing) Addr() net.Addr            { return &net.TCPAddr{} }

// The end comes before the beginning in few of the tries, and the more run at once, the more it does.
func TestPowerGoesBeforeItServes(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() {
			for range 300 {
				l := &closing{closed: make(chan struct{})}
				if err := (&Server{}).Serve(ctx, l); err != nil {
					t.Error(err)
					return
				}
				await.Within(t, l.closed, "the listener is closed")
			}
		})
	}
	wg.Wait()
}

// switched is a rack whose power is switched, and whose ids are given once let is closed.
type switched struct {
	source
	asked, let chan struct{}
	once       sync.Once
	given      atomic.Bool

	mu      sync.Mutex
	on      bool
	changed chan struct{}
}

func (h *switched) Of(enclosure string, run fabric.Run) map[string]uint64 {
	h.once.Do(func() { close(h.asked) })
	<-h.let
	h.given.Store(true)
	return h.source.Of(enclosure, run)
}

func (h *switched) State() (fabric.State, <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.rack.State
	state.Enclosures = maps.Clone(state.Enclosures)
	state.Enclosures["sw-1"] = fabric.Enclosure{Powered: h.on}
	return state, h.changed
}

func (h *switched) power(on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.on = on
	close(h.changed)
	h.changed = make(chan struct{})
}

func TestPowerGoesDuringACall(t *testing.T) {
	h := &switched{source: source{newRack()}, asked: make(chan struct{}), let: make(chan struct{}),
		on: true, changed: make(chan struct{})}
	l, err := net.Listen("tcp", isolate.Loopback())
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	store, err := partition.OpenDomain(filepath.Join(t.TempDir(), "p.json"), "nvlink/sw-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s := &Server{Fabric: h, Primary: "sw-1", IDs: h, Partitions: store, GPUPort: regexp.MustCompile(`^gpu(\d+)-`)}
	ctx, cancel := context.WithCancel(t.Context())
	over, ended, api := make(chan error), make(chan struct{}, 2), gate.New(func([]fabric.Fault) {})
	go func() {
		over <- api.Serve(ctx, h, "sw-1", address, func() {}, func(ctx context.Context, l net.Listener) error {
			err := s.Serve(ctx, l)
			if !h.given.Load() {
				t.Error("it ended before the call")
			}
			ended <- struct{}{}
			return err
		})
	}()
	atOnce := grpc.ConnectParams{Backoff: backoff.Config{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond},
		MinConnectTimeout: time.Minute} // or the delay is all the time that a busy computer has to connect
	c, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithConnectParams(atOnce))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	limited := standin.Context(t)
	client, ready := pb.NewNMX_ControllerClient(c), grpc.WaitForReady(true)
	go func() { <-h.asked; h.power(false) }()
	if g, err := client.GetGpuInfoList(limited, &pb.GetGpuInfoListRequest{}, ready); status.Code(err) != codes.Unavailable {
		t.Errorf("%v: %v", g, err)
	}
	close(h.let)
	await.Within(t, ended, "its end without power")
	h.power(true)
	if g, err := client.GetGpuInfoList(limited, &pb.GetGpuInfoListRequest{}, ready); err != nil || len(g.GpuInfoList) != 4 {
		t.Errorf("%v: %v", g, err)
	}
	cancel()
	if err := await.Within(t, over, "its end"); err != nil {
		t.Error(err)
	}
}
