// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/files/secret"
	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/nmxc/gpuid"
)

// domain is a driven NVLink, and a client of its NMX-C.
type domain struct {
	*driven
	ctx  context.Context
	conn *grpc.ClientConn
	pb.NMX_ControllerClient
}

func (d *domain) start() {
	d.Helper()
	d.driven.start()
	atOnce := grpc.ConnectParams{Backoff: backoff.Config{BaseDelay: time.Millisecond, MaxDelay: time.Millisecond},
		MinConnectTimeout: time.Minute} // or the delay is all the time that a busy computer has to connect
	conn, err := grpc.NewClient(d.at["nvl"].NVLink.NMXC, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithConnectParams(atOnce))
	if err != nil {
		d.Fatal(err)
	}
	d.Cleanup(func() { conn.Close() })
	d.conn, d.NMX_ControllerClient = conn, pb.NewNMX_ControllerClient(conn)
}

// noPower takes the power from the switch, and waits until the client has seen that its connection ended, and nothing listens. An
// act does not wait for NMX-C, which would else take a call and drop it once the power is back.
func (d *domain) noPower() {
	d.Helper()
	d.act("feed", `{"feed": "nvl-leaf-1", "on": false}`)
	if !d.conn.WaitForStateChange(d.ctx, connectivity.Ready) {
		d.Error("a connection outlives the power")
	}
	for {
		c, err := net.Dial("tcp", d.at["nvl"].NVLink.NMXC)
		if err != nil {
			return
		}
		c.Close()
	}
}

// newDomain has the GPUs of three hosts, of which the first has a BMC.
func newDomain(t *testing.T) *domain {
	t.Helper()
	return domainOf(t, standin.NewBMC(t, "host-1", map[string]string{"GPU_0": standin.GPU("0x2a")}).File)
}

// domainOf has the file of the BMCs.
func domainOf(t *testing.T, bmcs string, more ...string) *domain {
	t.Helper()
	d := &domain{driven: one(t, "nvlink", "nvl", threeHosts("nvl", "NVLink", 2), append(more, "--bmcs", bmcs)...),
		ctx: standin.Context(t)}
	d.start()
	return d
}

const (
	unknown  = pb.GpuHealth_NMX_GPU_HEALTH_UNKNOWN
	healthy  = pb.GpuHealth_NMX_GPU_HEALTH_HEALTHY
	unlinked = pb.GpuHealth_NMX_GPU_HEALTH_NO_NVLINK
)

// untilGPU waits until the GPU with the id is of the health.
func (d *domain) untilGPU(id uint64, health pb.GpuHealth) {
	d.Helper()
	for {
		all, err := d.GetGpuInfoList(d.ctx, &pb.GetGpuInfoListRequest{}, grpc.WaitForReady(true))
		if err != nil || len(all.GpuInfoList) != 3 {
			d.Fatalf("the GPUs are %v, %v; want %x as %v", all, err, id, health)
		}
		if slices.ContainsFunc(all.GpuInfoList, func(g *pb.GpuInfo) bool { return g.GpuUid == id && g.GpuHealth == health }) {
			return
		}
	}
}

// The file of the BMCs may be replaced at any time, also by one that others can read.
func TestBMCsOfAnOpenFile(t *testing.T) {
	file := standin.NewBMC(t, "host-1", nil).File
	read := closedBMCs(file, false)
	if b, err := read("host-1"); err != nil || b.Password == "" {
		t.Errorf("of a closed one it reads %q, %v", b.Redfish, err)
	}
	if err := os.Chmod(file, 0o604); err != nil {
		t.Fatal(err)
	}
	if b, err := read("host-1"); !errors.Is(err, secret.ErrOpen) || b != (gpuid.BMC{}) {
		t.Errorf("of an open one it reads %q, %v", b.Redfish, err)
	} else if !strings.HasSuffix(err.Error(), ": chmod 600, or give --insecure-files") {
		t.Errorf("of an open one it says %q", err)
	}
	if b, err := closedBMCs(file, true)("host-1"); err != nil || b.Password == "" {
		t.Errorf("with --insecure-files it reads %q of an open one, %v", b.Redfish, err)
	}
}

func TestBMCsAreReadOfAnOpenFile(t *testing.T) {
	file := standin.NewBMC(t, "host-1", map[string]string{"GPU_0": standin.GPU("0x2a")}).File
	if err := os.Chmod(file, 0o604); err != nil {
		t.Fatal(err)
	}
	domainOf(t, file, "--insecure-files").untilGPU(0x2a, healthy)
}

func TestNVLink(t *testing.T) {
	d := newDomain(t)
	d.untilGPU(0, unknown) // which no BMC tells of
	d.untilGPU(0x2a, healthy)
	d.act("path", `{"path": "host-1/gpu0-nvlink0", "out": true}`)
	d.untilGPU(0x2a, unlinked)
	d.act("path", `{"path": "host-1/gpu0-nvlink0", "out": false}`)
	d.untilGPU(0x2a, healthy)

	d.noPower()
	if _, err := d.GetGpuInfoList(d.ctx, &pb.GetGpuInfoListRequest{}); err == nil {
		t.Error("it answers after the power went")
	}
	d.act("feed", `{"feed": "nvl-leaf-1", "on": true}`)
	d.untilGPU(0x2a, healthy)
}

func (d *domain) create(name string, members ...uint64) {
	d.Helper()
	create := &pb.CreatePartitionRequest{Name: name}
	for _, id := range members {
		create.GpuResourceId = append(create.GpuResourceId, &pb.GpuResourceId{ResourceId: &pb.GpuResourceId_GpuUid{GpuUid: id}})
	}
	made, err := d.CreatePartition(d.ctx, create)
	if err != nil || made.ServerHeader.ReturnCode != pb.StReturnCode_NMX_ST_SUCCESS || made.PartitionId == nil {
		d.Fatalf("%s: %v, %v", name, made, err)
	}
}

// partitions are those of the domain, each as its number, its name and its GPUs, and before them the domain's own id.
func (d *domain) partitions() string {
	d.Helper()
	list, err := d.GetPartitionInfoList(d.ctx, &pb.GetPartitionInfoListRequest{}, grpc.WaitForReady(true))
	if err != nil {
		d.Fatal(err)
	}
	all := list.ServerHeader.DomainUuid
	for _, p := range list.PartitionInfoList {
		all += fmt.Sprintf(" %d %s %x", p.PartitionId.GetPartitionId(), p.Name, p.GpuUidList)
	}
	return all
}

// The partitions outlive the power of the switch and the program, and a restore has those of the snapshot, in a new run too.
func TestNVLinkPartitions(t *testing.T) {
	t.Parallel()
	d := newDomain(t)
	d.untilGPU(0x2a, healthy)
	d.create("a", 0x2a)
	was, file := d.partitions(), fmt.Sprintf(`{"file": %q}`, filepath.Join(t.TempDir(), "snapshot"))
	if !strings.HasSuffix(was, " 1 a [2a]") {
		t.Errorf("the partitions are %s", was)
	}
	same := func(when, want string) {
		t.Helper()
		if is := d.partitions(); is != want {
			t.Errorf("%s the partitions are %s, want %s", when, is, want)
		}
	}
	d.does("POST", "/v0/snapshot", file)
	d.create("b")
	more := d.partitions()
	if !strings.Contains(more, " b ") {
		t.Errorf("the partitions are %s", more)
	}
	d.noPower()
	d.act("feed", `{"feed": "nvl-leaf-1", "on": true}`)
	same("after the power", more)
	d.does("POST", "/v0/restore", file)
	same("restored", was)
	d.create("c")
	last := d.partitions()
	d.end(syscall.SIGKILL)
	d.start()
	same("in the next run", last)
	d.does("POST", "/v0/restore", file)
	same("restored in the next run", was)
}

func TestAMovedCableIsToldOfOnce(t *testing.T) {
	log := new(strings.Builder) // read once the program has ended
	d := one(t, "nvlink", "nvl", threeHosts("nvl", "NVLink", 2))
	d.log = log
	d.start()
	d.act("link", `{"link": "host-1/gpu0-nvlink0", "to": "nvl-leaf-1/p4"}`)
	d.act("link", `{"link": "host-2/gpu0-nvlink0", "to": "nvl-leaf-1/p1"}`)
	d.end(syscall.SIGTERM)
	if said := log.String(); strings.Count(said, "a cable is in another port") != 1 ||
		!strings.Contains(said, "cable=host-1/gpu0-nvlink0") {
		t.Errorf("it logged %s", said)
	}
}
