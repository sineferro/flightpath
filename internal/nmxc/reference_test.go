// SPDX-License-Identifier: Apache-2.0

package nmxc

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/reference"
)

const nmxcText = `# NMX-C

The calls of the service ` + "`%s`" + ` that ` + "`flightpath nvlink`" + ` answers.
[nmx_c.proto](../../internal/nmxc/pb/nmx_c.proto) defines them. A member of a request that is not named here is refused with
` + "`NMX_ST_NOT_SUPPORTED`" + `, but for ` + "`context` and `gateway_id`" + `, which say who asks and are passed over.
Each answer has ` + "`domain_uuid` and `return_code` in its `server_header`" + `. All other members that are not named here are
always empty.

| Call | What it does | Members of the request that are taken | Members of the answer that are given |
| --- | --- | --- | --- |
%s
## Not answered

These have the status ` + "`UNIMPLEMENTED`" + `:

%s`

// answers says whether the server has a call of its own, by calling it.
func answers(call func() error) bool { return status.Code(call()) != codes.Unimplemented }

func TestReference(t *testing.T) {
	_, s, _ := dial(t, newRack(), 16)
	if _, err := s.Partitions.Create(t.Context(), "a", []partition.GUID{10}, 1); err != nil {
		t.Fatal(err)
	}
	// What gives an answer all that it can have, where an empty request does not.
	one := &pb.PartitionId{PartitionId: 1}
	asks := map[string]proto.Message{
		"CreatePartition":         &pb.CreatePartitionRequest{Name: "b", GpuResourceId: uids(11)},
		"DeletePartition":         &pb.DeletePartitionRequest{PartitionId: &pb.PartitionId{PartitionId: 9}},
		"AddGpusToPartition":      &pb.UpdatePartitionRequest{PartitionId: one},
		"RemoveGpusFromPartition": &pb.UpdatePartitionRequest{PartitionId: one},
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), "nmxc.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	about := map[string]string{}
	for _, d := range parsed.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Recv != nil {
			about[f.Name.Name] = reference.Text(f.Doc)
		}
	}
	service := pb.File_nmx_c_proto.Services().ByName("NMX_Controller")
	var has, lacks []string
	for _, m := range pb.NMX_Controller_ServiceDesc.Methods {
		var answer any
		if !answers(func() (err error) {
			answer, err = m.Handler(s, t.Context(), func(r any) error {
				if ask := asks[m.MethodName]; ask != nil {
					proto.Merge(r.(proto.Message), ask)
				}
				return nil
			}, nil)
			return err
		}) {
			lacks = append(lacks, "- `"+m.MethodName+"`\n")
			continue
		}
		does, ok := strings.CutPrefix(about[m.MethodName], m.MethodName+" ")
		if !ok {
			t.Errorf("%s is answered, and has no comment that says what it does", m.MethodName)
			continue
		}
		members := counted(service.Methods().ByName(protoreflect.Name(m.MethodName)).Input(), "")
		if len(members) == 0 {
			members = []string{"None"}
		}
		given := given(answer.(proto.Message).ProtoReflect(), "")
		has = append(has, fmt.Sprintf("| `%s` | %s | %s | %s |\n", m.MethodName, strings.ToUpper(does[:1])+does[1:],
			strings.Join(members, ", "), strings.Join(given, ", ")))
	}
	for _, m := range pb.NMX_Controller_ServiceDesc.Streams {
		if answers(func() error { return m.Handler(s, silent{}) }) {
			t.Errorf("%s is a stream that is answered, for which this page has no place", m.StreamName)
		}
		lacks = append(lacks, "- `"+m.StreamName+"`, a stream\n")
	}
	slices.Sort(has)
	slices.Sort(lacks)
	reference.Is(t, "nmxc.md", reference.Header+fmt.Sprintf(nmxcText, pb.NMX_Controller_ServiceDesc.ServiceName,
		strings.Join(has, ""), strings.Join(lacks, "")))
}

// silent is a stream whose request is empty.
type silent struct{ grpc.ServerStream }

func (silent) RecvMsg(any) error { return nil }

// given is the members that an answer has, those of members with a dot, but for the header that every answer has.
func given(m protoreflect.Message, before string) []string {
	var all []string
	for i := range m.Descriptor().Fields().Len() {
		f := m.Descriptor().Fields().Get(i)
		switch name := string(f.Name()); {
		case name == "server_header" || !m.Has(f):
		case f.Message() == nil:
			all = append(all, "`"+before+name+"`")
		case f.IsList():
			for i := range m.Get(f).List().Len() {
				all = append(all, given(m.Get(f).List().Get(i).Message(), before+name+".")...)
			}
		default:
			all = append(all, given(m.Get(f).Message(), before+name+".")...)
		}
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// counted is the members of a request that are acted on, those of members with a dot.
func counted(m protoreflect.MessageDescriptor, before string) []string {
	var all []string
	for i := range m.Fields().Len() {
		f := m.Fields().Get(i)
		switch {
		case !acted[f.FullName()]:
		case f.Message() != nil:
			all = append(all, counted(f.Message(), before+string(f.Name())+".")...)
		default:
			all = append(all, "`"+before+string(f.Name())+"`")
		}
	}
	return all
}
