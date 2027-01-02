// SPDX-License-Identifier: Apache-2.0

package device

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/qemu/qemutest"

	"github.com/sineferro/flightpath/fabric"
)

const usernet = `Hub -1 (mgmt):
  Protocol[State]    FD  Source Address  Port   Dest. Address  Port RecvQ SendQ
  TCP[HOST_FORWARD]  14       127.0.0.1 40002       10.0.2.15   443     0     0
  TCP[HOST_FORWARD]  13       127.0.0.1 40001       10.0.2.15    22     0     0
  TCP[ESTABLISHED]   15       127.0.0.1 40003       10.0.2.15   443     0     0
  TCP[HOST_FORWARD]  12       127.0.0.1 40000       10.0.2.15    22     0     0
  UDP[HOST_FORWARD]  11       127.0.0.1 40004       10.0.2.15    22     0     0
  UDP[236 sec]       16       10.0.2.15    22        10.0.2.2 40005     0     0
`

// forwarding is leaf with forwards, and a QEMU that has them told as the test says before it is asked.
func forwarding(t *testing.T, says map[string]string, ports map[string]Target) (*bench, *Set, *qemutest.Proc) {
	t.Helper()
	b := newBench(t)
	conf, err := json.Marshal(playerConf{Hold: "set_link"})
	if err != nil {
		t.Fatal(err)
	}
	b.program.Configure(b.program.Path, qemutest.Conf{Player: conf})
	b.c.Machines[0].File.Management = Management{Forward: ports}
	s := b.open()
	s.Power("leaf", true, 1)
	p := b.program.Next()
	p.Await("set_link")
	for line, output := range says {
		p.MonitorFor(line, output)
	}
	p.Tell(map[string]any{"answer": true})
	return b, s, p
}

const add22 = "hostfwd_add mgmt tcp:127.0.0.1:0-:22"

var ssh = map[string]Target{"ssh": {22, "tcp"}}

func TestTheForwardsToTheManagementPort(t *testing.T) {
	b, s, p := forwarding(t, map[string]string{"info usernet": strings.ReplaceAll(usernet, "\n", "\r\n")},
		map[string]Target{"ssh": {22, "tcp"}, "https": {443, "tcp"}, "also": {22, "tcp"}, "snmp": {22, "udp"}})
	b.settle()
	human := func(line string) string { return `human-monitor-command {"command-line":"` + line + `"}` }
	check(t, commands(p), down0, down1, human(add22), human("hostfwd_add mgmt tcp:127.0.0.1:0-:443"),
		human("hostfwd_add mgmt udp:127.0.0.1:0-:22"), human(add22),
		human("info usernet"), cont)
	st, _ := s.Status("leaf")
	tcp := func(port string) fabric.Forward { return fabric.Forward{Address: "127.0.0.1:" + port, Protocol: "tcp"} }
	want := map[string]fabric.Forward{"also": tcp("40001"), "https": tcp("40002"), "ssh": tcp("40000"),
		"snmp": {Address: "127.0.0.1:40004", Protocol: "udp"}}
	if !maps.Equal(st.Management, want) {
		t.Errorf("%v", st.Management)
	}
	// They are those of one QEMU.
	p.Die()
	if st := b.state(Failed); st.Management != nil {
		t.Errorf("failed: %+v", st)
	}
	s.Power("leaf", true, 2)
	b.program.Next()
	s.Power("leaf", false, 0)
	if st, _ := s.Status("leaf"); st.Management != nil || st.Console == "" {
		t.Errorf("off: %+v", st)
	}
}

func TestAForwardThatFails(t *testing.T) {
	for name, says := range map[string]map[string]string{
		"it is refused":    {add22: "Could not set up host forwarding rule\r\n", "info usernet": usernet},
		"it is not listed": {"info usernet": "Hub -1 (mgmt):\r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			b, _, p := forwarding(t, says, ssh)
			st := b.state(Failed)
			if st.Why != "its QEMU refused a forward" || st.Management != nil {
				t.Errorf("%+v", st)
			}
			gone(t, p)
			if slices.Contains(p.Sync(), "cont") {
				t.Error("its guest was let go")
			}
		})
	}
}
