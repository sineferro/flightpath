// SPDX-License-Identifier: Apache-2.0

package command

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/libhootl/net/iblink"

	"github.com/sineferro/libhootl/testing/isolate"
)

// twoRails has four hosts with a port at each of two leaves, and two spines.
const twoRails = "apiVersion: flightpath/v0\nkind: Network\ntechnology: NDR\nlanes: 4\n" +
	"adapters: [{rail: 1, plane: 1}, {rail: 2, plane: 1}]\nhosts: {\"tray-{1..4}\": {}}\n" +
	"switches: {\"ib-leaf-{1..2}\": {level: 1, plane: 1, ports: 6}, \"ib-spine-{1..2}\": {level: 2, plane: 1, ports: 2}}\n" +
	"cables: [{a: \"tray-{1..4}/hca0\", b: \"ib-leaf-1/p{1..4}\"}, {a: \"tray-{1..4}/hca1\", b: \"ib-leaf-2/p{1..4}\"},\n" +
	"  {a: ib-leaf-1/p5, b: ib-spine-1/p1}, {a: ib-leaf-1/p6, b: ib-spine-2/p1},\n" +
	"  {a: ib-leaf-2/p5, b: ib-spine-1/p2}, {a: ib-leaf-2/p6, b: ib-spine-2/p2}]\n"

// twoRailsCables has the other end of each cable of these, by the one that names it.
func twoRailsCables() map[string]string {
	cables := map[string]string{}
	for rail := range 2 {
		for tray := range 4 {
			cables[fmt.Sprintf("tray-%d/hca%d", tray+1, rail)] = fmt.Sprintf("ib-leaf-%d/p%d", rail+1, tray+1)
		}
		for spine := range 2 {
			cables[fmt.Sprintf("ib-leaf-%d/p%d", rail+1, spine+5)] = fmt.Sprintf("ib-spine-%d/p%d", spine+1, rail+1)
		}
	}
	return cables
}

// ibNet is a driven InfiniBand on the real programs, as diagnostic programs see it.
type ibNet struct {
	*driven
	ctx          context.Context
	env          []string // of a diagnostic program at the manager's port
	links, query string   // the programs iblinkinfo and smpquery
	in           string   // a directory for them, as ibsim's library makes files where it runs
}

func newIBNet(t *testing.T, more ...string) *ibNet {
	t.Helper()
	programs := ibPrograms(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*standin.Limit)
	t.Cleanup(cancel)
	return &ibNet{ctx: ctx, links: programs["IBLINKINFO"], query: programs["SMPQUERY"], in: t.TempDir(),
		driven: one(t, "infiniband", "ib", twoRails, append([]string{"--ibsim", programs["IBSIM"],
			"--umad2sim", programs["UMAD2SIM"], "--opensm", programs["OPENSM"]}, more...)...)}
}

func (r *ibNet) start() {
	r.Helper()
	r.driven.start()
	r.env = os.Environ()
	for name, value := range r.at["ib"].InfiniBand.Environment {
		r.env = append(r.env, name+"="+value)
	}
}

// until asks again until there is no error.
func (r *ibNet) until(what string, ask func() error) {
	r.Helper()
	for {
		err := ask()
		if err == nil {
			return
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-r.ctx.Done():
			r.Fatalf("%s: %v", what, err)
		}
	}
}

func (r *ibNet) pull(path string, out bool) {
	r.Helper()
	r.act("path", fmt.Sprintf(`{"path": %q, "out": %t}`, path, out))
}

func (r *ibNet) power(name string, on bool) {
	r.Helper()
	r.act("feed", fmt.Sprintf(`{"feed": %q, "on": %t}`, name, on))
}

// port is what iblinkinfo says of a port of a switch.
type port struct {
	state, peer string // the peer as enclosure/port
	lid         string // of the peer
}

var linkLine = regexp.MustCompile(
	`(?m)^0x\w+ +"\s*(\S+)" +(\d+) +(\d+)\[.*?\] ==\(\s*(.*?)\)==> +(?:0x\w+ +(\d+) +(\d+))?\[.*?\] "(.*?)"`)

// see asks each switch for its ports: every cable ends at one, and a switch knows its own ports whatever is dark.
func (r *ibNet) see() (map[string]port, map[string]string, error) {
	ports, lids := map[string]port{}, map[string]string{}
	for _, sw := range []string{"ib-leaf-1", "ib-leaf-2", "ib-spine-1", "ib-spine-2"} {
		cmd := exec.CommandContext(r.ctx, r.links, "-l")
		cmd.Dir, cmd.Env = r.in, slices.Concat(r.env, []string{"SIM_HOST=" + sw})
		out, err := cmd.Output()
		if err != nil {
			return nil, nil, err
		}
		for _, l := range linkLine.FindAllStringSubmatch(string(out), -1) {
			if l[1] != sw {
				continue
			}
			lids[sw] = l[2]
			p := port{state: strings.Join(strings.Fields(l[4]), " "), peer: l[7]}
			if l[7] != "" {
				lids[l[7]] = l[5]
				if !strings.Contains(l[7], "/") {
					p.peer += "/p" + l[6]
				}
			}
			ports[sw+"/p"+l[3]] = p
		}
	}
	return ports, lids, nil
}

// untilLinks waits until the fabric has these cables down and the others up.
func (r *ibNet) untilLinks(down ...string) {
	r.Helper()
	r.until("the fabric's links", func() error {
		ports, _, err := r.see()
		if err != nil {
			return err
		}
		if len(ports) != 16 {
			return fmt.Errorf("%d ports", len(ports))
		}
		for a, b := range twoRailsCables() {
			up := !slices.Contains(down, a)
			for _, end := range [][2]string{{a, b}, {b, a}} {
				p, isSwitch := ports[end[0]]
				if isSwitch && (up != strings.HasSuffix(p.state, "LinkUp") || up != (p.peer == end[1])) {
					return fmt.Errorf("%s to %s is %+v; want %t", a, b, p, up)
				}
			}
		}
		return nil
	})
}

// untilActive waits until the manager has given every link that is up its state, and gives the LIDs.
func (r *ibNet) untilActive(links int) (lids map[string]string) {
	r.Helper()
	r.until("the manager's work", func() error {
		ports, all, err := r.see()
		if err != nil {
			return err
		}
		ends := 0
		for name, p := range ports {
			if p.peer == "" {
				continue
			}
			if !strings.Contains(p.state, "106.25 Gbps Active/") {
				return fmt.Errorf("%s is %+v", name, p)
			}
			if ends++; strings.Contains(p.peer, "/hca") {
				ends++
			}
		}
		if ends != 2*links {
			return fmt.Errorf("%d ends have a link; want %d", ends, 2*links)
		}
		if slices.Contains(slices.Collect(maps.Values(all)), "0") {
			return errors.New("a LID is not given yet")
		}
		lids = all
		return nil
	})
	return lids
}

func ibPrograms(t *testing.T) map[string]string {
	programs := map[string]string{}
	for _, name := range []string{"IBSIM", "UMAD2SIM", "OPENSM", "IBLINKINFO", "SMPQUERY"} {
		if programs[name] = os.Getenv("FLIGHTPATH_" + name); programs[name] == "" {
			t.Skipf("FLIGHTPATH_%s names no program to run", name)
		}
	}
	return programs
}

// Every cable and every switch goes and comes back, over a new start of the program and while OpenSM's host is dark. Each card
// keeps its LID.
func TestInfiniband(t *testing.T) {
	r := newIBNet(t, "--manager", "tray-1/hca0", "--routes")
	r.start()
	if at := r.at["ib"]; at.InfiniBand.UFM != "" || at.InfiniBand.GUIDs != nil {
		t.Errorf("it is ready with %+v", at) // of an API and cards that were not asked for
	}
	// The cable that is out at first gives its adapter the last LID. A manager without what it kept would give it another.
	r.pull("tray-2/hca0", true)
	r.end(syscall.SIGTERM)
	if err := os.RemoveAll(filepath.Join(r.args[3], "ib")); err != nil { // and OpenSM never saw it
		t.Fatal(err)
	}
	r.start()
	r.untilLinks("tray-2/hca0")
	r.untilActive(11)
	r.pull("tray-2/hca0", false)
	r.untilLinks()
	lids := r.untilActive(12)
	r.end(syscall.SIGTERM)
	r.start()
	sameLIDs := func(when string) {
		t.Helper()
		if got := r.untilActive(12); !maps.Equal(got, lids) {
			t.Errorf("%s the LIDs are %v; were %v", when, got, lids)
		}
	}
	sameLIDs("after a new start")
	if _, err := os.Stat(filepath.Join(r.args[3], "ib", "routes", "opensm-lfts.dump")); err != nil {
		t.Error(err)
	}

	paths := slices.Sorted(maps.Keys(twoRailsCables()))
	for _, path := range paths {
		r.pull(path, true)
		r.untilLinks(path)
		r.pull(path, false)
		r.untilLinks()
	}
	for _, out := range []bool{true, false} {
		for _, path := range paths {
			r.pull(path, out)
		}
		if out {
			r.untilLinks(paths...)
		}
	}
	r.untilLinks()
	sameLIDs("after all cables")

	of := func(names ...string) (down []string) {
		for a, b := range twoRailsCables() {
			if slices.ContainsFunc(names, func(name string) bool { return strings.Contains(a+" "+b, name+"/") }) {
				down = append(down, a)
			}
		}
		return down
	}
	r.power("ib-leaf-1", false)
	r.power("ib-spine-1", false)
	r.untilLinks(of("ib-leaf-1", "ib-spine-1")...)
	r.power("ib-leaf-1", true)
	r.untilLinks(of("ib-spine-1")...)
	r.power("ib-spine-1", true)
	r.untilLinks()
	sameLIDs("after the switches")

	// Links change while the manager is dark, and it finds them.
	r.power("tray-1", false)
	r.untilLinks(of("tray-1")...)
	r.pull("ib-leaf-1/p6", true)
	r.pull("tray-3/hca1", true)
	r.untilLinks(append(of("tray-1"), "ib-leaf-1/p6", "tray-3/hca1")...)
	r.pull("tray-3/hca1", false)
	r.untilLinks(append(of("tray-1"), "ib-leaf-1/p6")...)
	if ports, _, err := r.see(); err != nil || !strings.Contains(ports["ib-leaf-2/p3"].state, "Initialize") {
		t.Errorf("there is no manager, and the link is %+v, %v", ports["ib-leaf-2/p3"], err)
	}
	r.power("tray-1", true)
	r.untilLinks("ib-leaf-1/p6")
	r.untilActive(11)
	r.pull("ib-leaf-1/p6", false)
	r.untilLinks()
	sameLIDs("after the manager was dark")
}

// Two rails that are subnets of their own, in one serve: each manager has its own fabric, and what is done to one leaves the
// other as it was.
func TestInfinibandTwoSubnets(t *testing.T) {
	programs := ibPrograms(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*standin.Limit)
	defer cancel()
	each := fmt.Sprintf("infiniband: {ibsim: %s, umad2sim: %s, opensm: %s}", programs["IBSIM"], programs["UMAD2SIM"],
		programs["OPENSM"])
	r := &ibNet{ctx: ctx, in: t.TempDir(), driven: several(t, "  rail0: {file: rail0.yaml, "+each+"}\n"+
		"  rail1: {file: rail1.yaml, "+each+"}\n",
		map[string]string{"rail0.yaml": threeHosts("rail0", "NDR", 4), "rail1.yaml": secondPort("rail1", "NDR", 4)})}
	r.driven.start()
	// sees waits until the manager of a rail has made these hosts' links active, and its fabric has no other node.
	sees := func(rail, port string, hosts ...int) {
		t.Helper()
		env := os.Environ()
		for name, value := range r.at[rail].InfiniBand.Environment {
			env = append(env, name+"="+value)
		}
		want := []string{}
		for _, host := range hosts {
			want = append(want, fmt.Sprintf("%s-leaf-1 host-%d/%s", rail, host, port))
		}
		r.until(rail, func() error {
			cmd := exec.CommandContext(r.ctx, programs["IBLINKINFO"], "-l")
			cmd.Dir, cmd.Env = r.in, env
			out, err := cmd.Output()
			if err != nil {
				return err
			}
			got := []string{}
			for _, l := range linkLine.FindAllStringSubmatch(string(out), -1) {
				if l[7] != "" && strings.HasSuffix(l[1], "-leaf-1") {
					if !strings.Contains(l[4], "Active/") {
						return fmt.Errorf("%s to %s is %s", l[1], l[7], l[4])
					}
					got = append(got, l[1]+" "+l[7])
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				return fmt.Errorf("the links are %q, want %q", got, want)
			}
			return nil
		})
	}
	sees("rail0", "hca0", 1, 2, 3)
	sees("rail1", "hca1", 1, 2, 3)
	r.act("fault", `{"network": "rail0", "kind": "manager-crash", "on": true}`)
	r.pull("host-2/hca1", true)
	sees("rail1", "hca1", 1, 3)
	r.pull("host-2/hca1", false)
	sees("rail1", "hca1", 1, 2, 3)
	r.act("fault", `{"network": "rail0", "kind": "manager-crash", "on": false}`)
	r.pull("host-3/hca0", true)
	sees("rail0", "hca0", 1, 2)
	sees("rail1", "hca1", 1, 2, 3)
	if is := r.status(); is["valid"] != true {
		t.Error("it is not valid:", is["why"])
	}
}

// ufm is a client of UFM's API.
type ufm struct {
	*testing.T
	base string
	http http.Client
}

const ufmToken = "a-token-of-a-test"

// ufmArgs has the API over TLS, and the certificate that it shows.
func ufmArgs(t *testing.T) (args []string, shown *issued) {
	t.Helper()
	address := isolate.Loopback()
	shown = issue(t, nil, x509.Certificate{IPAddresses: []net.IP{netip.MustParseAddrPort(address).Addr().AsSlice()}})
	return []string{"--ufm-listen", address, "--ufm-token-file", networkFile(t, "ufm-token", ufmToken+"\n"),
		"--ufm-cert", shown.cert, "--ufm-key", shown.key, "--ufm-version", "7.8.9"}, shown
}

func newUFM(t *testing.T, address string, shown *issued) *ufm {
	trusted := x509.NewCertPool()
	trusted.AddCert(shown.Certificate)
	u := &ufm{T: t, base: "https://" + strings.TrimPrefix(address, "https://") + "/ufmRestV3/",
		http: http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: trusted}}}}
	t.Cleanup(u.http.CloseIdleConnections)
	return u
}

// ask is a request with a token, which gives the status, 0 for no connection, and what the answer has.
func (u *ufm) ask(token, method, path string, body any) (status int, answer string, err error) {
	u.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		u.Fatal(err)
	}
	req, err := http.NewRequestWithContext(standin.Context(u.T), method, u.base+path, bytes.NewReader(b))
	if err != nil {
		u.Fatal(err)
	}
	req.Header.Set("Authorization", "Basic "+token)
	res, err := u.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, err = io.ReadAll(res.Body)
	return res.StatusCode, string(b), err
}

func (u *ufm) call(method, path string, body, into any) {
	u.Helper()
	status, answer, err := u.ask(ufmToken, method, path, body)
	if err != nil || status/100 != 2 {
		u.Fatalf("%s %s: %d %s, %v", method, path, status, answer, err)
	}
	if into != nil {
		if err := json.Unmarshal([]byte(answer), into); err != nil {
			u.Fatal(err)
		}
	}
}

func (u *ufm) bind(key, membership string, index0 bool, guids ...string) {
	u.Helper()
	u.call("POST", "resources/pkeys", object{"pkey": key, "ip_over_ib": true, "membership": membership, "index0": index0,
		"guids": guids}, nil)
}

func (u *ufm) unbind(key string, guids ...string) {
	u.Helper()
	u.call("POST", "actions/remove_guids_from_pkey", object{"pkey": key, "guids": guids}, nil)
}

// list is the ports of each partition but the default one, and its QoS.
func (u *ufm) list() map[string]string {
	u.Helper()
	var all map[string]struct {
		QoS   map[string]float64 `json:"qos_conf"`
		GUIDs []struct{ GUID string }
	}
	u.call("GET", "resources/pkeys?guids_data=true&qos_conf=true", nil, &all)
	if p, there := all["0x7fff"]; !there || len(p.GUIDs) != 0 {
		u.Errorf("the default partition is %v, %t", p, there)
	}
	delete(all, "0x7fff")
	list := map[string]string{}
	for key, p := range all {
		list[key] = fmt.Sprintf("%v %v", p.QoS, p.GUIDs)
	}
	return list
}

// shows has each adapter's port as the API lists it, by enclosure/port.
func (u *ufm) shows() map[string]string {
	u.Helper()
	var ports []struct {
		GUID, DName  string
		SystemName   string `json:"system_name"`
		LogicalState string `json:"logical_state"`
		LID          int
	}
	u.call("GET", "resources/ports?sys_type=Computer", nil, &ports)
	all := map[string]string{}
	for _, p := range ports {
		all[p.SystemName+"/"+p.DName] = fmt.Sprintf("%s %d %s", p.GUID, p.LID, p.LogicalState)
	}
	return all
}

// own has an adapter's port answer for itself, which needs no manager. One without a link does not answer.
func (r *ibNet) own(port, what string) (string, error) {
	cmd := exec.CommandContext(r.ctx, r.query, "-D", what, "0")
	cmd.Dir, cmd.Env = r.in, slices.Concat(r.env, []string{"SIM_HOST=" + port})
	out, err := cmd.Output()
	return string(out), err
}

func (r *ibNet) guid(port string) string {
	r.Helper()
	out, err := r.own(port, "nodeinfo")
	found := regexp.MustCompile(`PortGuid:\.*0x([0-9a-f]+)`).FindStringSubmatch(out)
	if err != nil || found == nil {
		r.Fatalf("%s has no GUID: %v\n%s", port, err, out)
	}
	return found[1]
}

var trays = []string{"tray-1", "tray-2", "tray-3", "tray-4"}

var tableKey = regexp.MustCompile(`0x[0-9a-f]{4}\b`)

const noAnswer = "no answer"

// keys is the P_Keys in the table of each adapter's port, the first one first and the others in order.
func (r *ibNet) keys() map[string]string {
	tables := map[string]string{}
	for _, tray := range trays {
		for _, hca := range []string{"/hca0", "/hca1"} {
			out, err := r.own(tray+hca, "pkeys")
			keys := tableKey.FindAllString(out, -1)
			if err != nil || len(keys) == 0 {
				tables[tray+hca] = noAnswer
				continue
			}
			slices.Sort(keys[1:])
			tables[tray+hca] = strings.Join(slices.DeleteFunc(keys, func(key string) bool { return key == "0x0000" }), " ")
		}
	}
	return tables
}

// tables is what the ports have if these have more than the default key.
func tables(but map[string]string) map[string]string {
	all := map[string]string{}
	for _, tray := range trays {
		all[tray+"/hca0"], all[tray+"/hca1"] = "0xffff", "0xffff"
	}
	maps.Copy(all, but)
	return all
}

func (r *ibNet) untilKeys(what string, but map[string]string) {
	r.Helper()
	began, want := time.Now(), tables(but)
	r.until(what, func() error {
		if got := r.keys(); !maps.Equal(got, want) {
			return fmt.Errorf("%v; want %v", got, want)
		}
		return nil
	})
	r.Logf("%s after %v", what, time.Since(began))
}

// The ports have the P_Keys that UFM's API gives them, as smpquery sees them, over the power of OpenSM's host, a restore and a
// new run. Who asks needs the token, and sees by the certificate whom.
func TestInfinibandUFM(t *testing.T) {
	more, shown := ufmArgs(t)
	r := newIBNet(t, append(more, "--manager", "tray-1/hca0")...)
	r.start()
	u := newUFM(t, r.at["ib"].InfiniBand.UFM, shown)
	lids := r.untilActive(12)
	ports, guids := map[string]string{}, map[string]string{}
	for _, tray := range trays {
		for _, port := range []string{tray + "/hca0", tray + "/hca1"} {
			guids[port] = r.guid(port)
			ports[port] = guids[port] + " " + lids[port] + " Active"
		}
	}
	if got := u.shows(); !maps.Equal(got, ports) {
		t.Errorf("the ports are %v; want %v", got, ports)
	}
	renewed := issue(t, nil, x509.Certificate{IPAddresses: shown.IPAddresses})
	renew(t, shown, renewed)
	u.http.CloseIdleConnections()
	u = newUFM(t, r.at["ib"].InfiniBand.UFM, renewed)
	shown.Certificate = renewed.Certificate // for a client of a later run
	var version, conf map[string]any
	u.call("GET", "app/ufm_version", nil, &version)
	u.call("GET", "app/smconf", nil, &conf)
	info, err := r.own("tray-2/hca0", "portinfo")
	if prefix := conf["subnet_prefix"].(string); version["ufm_release_version"] != "7.8.9" || err != nil ||
		!regexp.MustCompile(`GidPrefix:\.*`+prefix+`\n`).MatchString(info) {
		t.Errorf("%v, and OpenSM has %v, %v:\n%s", version, conf, err, info)
	}

	r.untilKeys("no partition", nil)
	u.bind("0x10", "full", false, guids["tray-1/hca1"], guids["tray-4/hca1"])
	u.bind("0x10", "limited", false, guids["tray-2/hca0"])
	r.untilKeys("a partition", map[string]string{"tray-1/hca1": "0xffff 0x8010", "tray-2/hca0": "0xffff 0x0010",
		"tray-4/hca1": "0xffff 0x8010"})
	u.bind("0x11", "limited", false, guids["tray-2/hca0"])
	u.bind("0x11", "full", true, guids["tray-3/hca0"])
	u.bind("0x10", "full", false, guids["tray-2/hca0"])
	u.unbind("0x10", guids["tray-4/hca1"])
	u.call("PUT", "resources/pkeys/qos_conf", object{"pkey": "0x10", "mtu_limit": 4, "service_level": 1, "rate_limit": 200}, nil)
	atSnapshot := map[string]string{"tray-1/hca1": "0xffff 0x8010", "tray-2/hca0": "0xffff 0x0011 0x8010",
		"tray-3/hca0": "0x8011 0xffff"}
	r.untilKeys("more changes", atSnapshot)
	listed := u.list()
	members := slices.Sorted(slices.Values([]string{guids["tray-1/hca1"], guids["tray-2/hca0"]}))
	if want := "map[mtu_limit:4 rate_limit:200 service_level:1] [{" + strings.Join(members, "} {") + "}]"; len(listed) != 2 ||
		listed["0x10"] != want {
		t.Errorf("the partitions are %v; want %s", listed, want)
	}
	file := fmt.Sprintf(`{"file": %q}`, filepath.Join(t.TempDir(), "snapshot"))
	r.does("POST", "/v0/snapshot", file)

	// The API and OpenSM go with the power, and the ports keep what they have.
	r.power("tray-1", false)
	r.until("no API without power", func() error {
		if _, _, err := u.ask(ufmToken, "GET", "app/ufm_version", nil); !errors.Is(err, syscall.ECONNREFUSED) {
			return fmt.Errorf("it gives %w", err)
		}
		return nil
	})
	dark := maps.Clone(atSnapshot)
	dark["tray-1/hca0"], dark["tray-1/hca1"] = noAnswer, noAnswer
	if got := r.keys(); !maps.Equal(got, tables(dark)) {
		t.Errorf("without a manager the ports have %v", got)
	}
	r.power("tray-1", true)
	r.until("the API", func() error { _, _, err := u.ask(ufmToken, "GET", "app/ufm_version", nil); return err })
	if got := u.list(); !maps.Equal(got, listed) {
		t.Errorf("after the power the partitions are %v", got)
	}

	r.pull("tray-3/hca0", true)
	ports["tray-3/hca0"] = strings.Replace(ports["tray-3/hca0"], "Active", "Down", 1)
	r.until("a cable is out", func() error {
		if got := u.shows(); !maps.Equal(got, ports) {
			return fmt.Errorf("the ports are %v; want %v", got, ports)
		}
		return nil
	})
	u.unbind("0x10", guids["tray-1/hca1"], guids["tray-2/hca0"])
	r.untilKeys("one is left", map[string]string{"tray-2/hca0": "0xffff 0x0011", "tray-3/hca0": noAnswer})
	r.does("POST", "/v0/restore", file)
	r.untilKeys("the snapshot is restored", atSnapshot)
	r.untilLinks()

	u.bind("0x12", "full", false, guids["tray-4/hca0"])
	r.end(syscall.SIGTERM)
	r.start()
	u = newUFM(t, r.at["ib"].InfiniBand.UFM, shown)
	now := maps.Clone(atSnapshot)
	now["tray-4/hca0"] = "0xffff 0x8012"
	r.untilKeys("a new run", now)
	r.does("POST", "/v0/restore", file)
	r.untilKeys("a new run has the snapshot", atSnapshot)
	if got := u.list(); !maps.Equal(got, listed) {
		t.Errorf("the partitions are %v; want %v", got, listed)
	}
}

// A port takes 64 P_Keys, and any of them as the first.
func TestInfinibandPortWithAllItsKeys(t *testing.T) {
	more, shown := ufmArgs(t)
	r := newIBNet(t, append(more, "--manager", "tray-1/hca0")...)
	r.start()
	u, guid := newUFM(t, r.at["ib"].InfiniBand.UFM, shown), r.guid("tray-2/hca0")
	table := []string{"0xffff"}
	for key := 1; key <= 63; key++ {
		u.bind(fmt.Sprintf("0x%x", key), "full", false, guid)
		table = append(table, fmt.Sprintf("0x%04x", key|0x8000))
	}
	r.untilKeys("all keys", map[string]string{"tray-2/hca0": strings.Join(table, " ")})
	u.bind("0x5", "full", true, guid)
	rest := slices.Sorted(slices.Values(slices.Concat(table[:5], table[6:])))
	r.untilKeys("one of them first", map[string]string{"tray-2/hca0": "0x8005 " + strings.Join(rest, " ")})
}

// Nothing would answer in silence if another program took the port while the manager was dark. The network fails, and says why.
func TestInfinibandUFMCannotListen(t *testing.T) {
	ibsim, opensm := standin.Programs(t)
	more, shown := ufmArgs(t)
	d := one(t, "infiniband", "ib", threeHosts("ib", "NDR", 4), append(more, "--ibsim", ibsim, "--opensm", opensm,
		"--umad2sim", os.DevNull)...)
	d.start()
	u := newUFM(t, d.at["ib"].InfiniBand.UFM, shown)
	d.act("feed", `{"feed": "host-1", "on": false}`)
	address := strings.TrimPrefix(d.at["ib"].InfiniBand.UFM, "https://")
	var l net.Listener
	for limit := time.Now().Add(standin.Limit); l == nil; { // its own is closed a moment after the power
		var err error
		if l, err = net.Listen("tcp", address); err != nil && time.Now().After(limit) {
			t.Fatal(err)
		}
	}
	defer l.Close()
	seq := d.seq()
	d.act("feed", `{"feed": "host-1", "on": true}`)
	failed := d.after(seq, "the failure", func(e object) bool { return e["kind"] == "network-failed" && e["key"] == "ib" })
	if says, _ := failed[len(failed)-1]["error"].(string); !strings.Contains(says, "address already in use") {
		t.Errorf("it failed with %v", failed[len(failed)-1])
	}
	l.Close()
	d.startAgain("ib")
	if status, answer, err := u.ask(ufmToken, "GET", "app/ufm_version", nil); status != 200 {
		t.Errorf("started again it answers %d %s, %v", status, answer, err)
	}
}

// child is the process of a program that another one runs, 0 for none.
func child(of int, program string) int {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		b, _ := os.ReadFile(path)
		var pid, parent int
		var name, state string
		if fmt.Sscanf(string(b), "%d %s %s %d", &pid, &name, &state, &parent); parent == of &&
			name == "("+program+")" && state != "Z" {
			return pid
		}
	}
	return 0
}

// What goes away while flightpath runs: OpenSM and the power.
func TestInfinibandUFMOutlives(t *testing.T) {
	t.Parallel()
	ibsim, opensm := standin.Programs(t)
	t.Run("on stand-ins", func(t *testing.T) { testOutlives(t, ibsim, opensm, os.DevNull) })
	t.Run("on the real programs", func(t *testing.T) {
		programs := ibPrograms(t)
		testOutlives(t, programs["IBSIM"], programs["OPENSM"], programs["UMAD2SIM"])
	})
}

func testOutlives(t *testing.T, ibsim, opensm, umad2sim string) {
	more, shown := ufmArgs(t)
	d := one(t, "infiniband", "ib", threeHosts("ib", "NDR", 4),
		append(more, "--ibsim", ibsim, "--opensm", opensm, "--umad2sim", umad2sim)...)
	d.start()
	u := newUFM(t, d.at["ib"].InfiniBand.UFM, shown)
	if status, _, err := u.ask("another", "GET", "resources/ports", nil); status != http.StatusUnauthorized {
		t.Errorf("with another token it answers %d, %v", status, err)
	}
	_, listed, err := u.ask(ufmToken, "GET", "resources/ports", nil)
	found := regexp.MustCompile(`"guid":"(\w+)"`).FindStringSubmatch(listed)
	if err != nil || found == nil {
		t.Fatal(listed, err)
	}
	bind := func(key string) func() (int, string, error) {
		return func() (int, string, error) {
			return u.ask(ufmToken, "POST", "resources/pkeys", object{"pkey": key, "ip_over_ib": false, "membership": "full",
				"index0": false, "guids": found[1:]})
		}
	}
	list := func() (int, string, error) { return u.ask(ufmToken, "GET", "resources/pkeys", nil) }
	// until asks again until a call has the status, 0 for no connection, and the text in its answer.
	until := func(what string, status int, says string, ask func() (int, string, error)) {
		t.Helper()
		for limit := time.Now().Add(standin.Limit); ; time.Sleep(time.Millisecond) {
			got, answer, err := ask()
			if got == status && strings.Contains(answer, says) && (status != 0 || errors.Is(err, syscall.ECONNREFUSED)) {
				return
			}
			if time.Now().After(limit) {
				t.Fatalf("%s: %d %s, %v", what, got, answer, err)
			}
		}
	}
	until("a partition", 200, "{}", bind("0x1"))
	pid := child(d.pid, "opensm")
	if pid == 0 || syscall.Kill(pid, syscall.SIGKILL) != nil {
		t.Fatalf("OpenSM is process %d, and is not killed", pid)
	}
	until("a change without OpenSM", 503, "the subnet manager is not running", bind("0x4"))
	if status, answer, err := u.ask(ufmToken, "GET", "resources/ports", nil); status != 200 || answer != listed {
		t.Errorf("without OpenSM the ports are %d %s, %v", status, answer, err)
	}
	until("a change with the next OpenSM", 200, "{}", bind("0x5"))
	if again := child(d.pid, "opensm"); again == 0 || again == pid {
		t.Errorf("OpenSM was process %d and is %d", pid, again)
	}
	d.act("feed", `{"feed": "host-1", "on": false}`)
	until("the API without power", 0, "", list)
	d.act("feed", `{"feed": "host-1", "on": true}`)
	until("the partitions after the power", 200, `"0x5"`, list)
}

// The card of a --data-port has its GUID in the line, or the one that it is given, and is on the fabric once it sends to
// --data-listen. With another in the next run the port has another LID, and is not in the partition that it was in.
func TestInfinibandCards(t *testing.T) {
	programs := ibPrograms(t)
	more, shown := ufmArgs(t)
	at := standin.FreeUDP(t)
	d := one(t, "infiniband", "ib", threeHosts("ib", "NDR", 4), append(more, "--ibsim", programs["IBSIM"],
		"--opensm", programs["OPENSM"], "--umad2sim", programs["UMAD2SIM"], "--data-listen", at)...)
	args, was, lid := d.args, "", ""
	for _, given := range []string{"", "02:a5:00:00:00:00:71:01"} {
		option := "host-3/hca0"
		if given != "" {
			option += "=" + given
		}
		d.args = slices.Concat(args, []string{"--data-port", option})
		stop := d.start()
		text := d.at["ib"].InfiniBand.GUIDs["host-3/hca0"]
		guid, err := strconv.ParseUint(strings.ReplaceAll(text, ":", ""), 16, 64)
		if err != nil || len(d.at["ib"].InfiniBand.GUIDs) != 1 || given != "" && text != given {
			t.Fatalf("with %q the cards are %v, %v", given, d.at["ib"].InfiniBand.GUIDs, err)
		}
		card, err := net.Dial("udp4", at)
		if err != nil {
			t.Fatal(err)
		}
		defer card.Close()
		isActive(t, card, guid)
		u := newUFM(t, d.at["ib"].InfiniBand.UFM, shown)
		is := fmt.Sprintf("%016x", guid)
		shows := strings.Fields(u.shows()["host-3/hca0"])
		if shows[0] != is || shows[1] == lid {
			t.Errorf("UFM's API has the port as %v, want %s and another LID than %q", shows, is, lid)
		}
		if given == "" {
			u.bind("0x10", "full", false, is)
			was, lid = is, shows[1]
		} else if in := u.list()["0x10"]; !strings.Contains(in, was) || strings.Contains(in, is) {
			t.Errorf("the partition has %s, want %s alone", in, was)
		} else if u.unbind("0x10", was); len(u.list()) != 0 {
			t.Errorf("%s is still in %v", was, u.list())
		}
		stop()
	}
}

// isActive answers for the port of a card until it is set to be active.
func isActive(t *testing.T, card net.Conn, guid uint64) {
	t.Helper()
	const answer, set, portInfo, state, active = 0x81, 2, 0x15, 32, 4
	card.SetDeadline(time.Now().Add(standin.Limit))
	card.Write(iblink.Link(iblink.Connect, guid))
	has := make([]byte, 64)
	has[state] = 2 // there is a link
	for b := make([]byte, iblink.MaxSize); ; {
		n, err := card.Read(b)
		if err != nil {
			t.Fatal("the card is never active:", err)
		}
		p, err := iblink.Parse(b[:n])
		if err != nil {
			t.Fatal(err)
		}
		mad, _ := p.MAD()
		if mad == nil || mad[17] != portInfo {
			continue
		}
		data := mad[64:128]
		if mad[3] == set {
			if to := data[state] & 0xf; to == active {
				return
			} else if to == 0 { // no change
				data[state] |= has[state] & 0xf
			}
			copy(has, data)
		}
		mad[3], mad[4] = answer, 0x80
		copy(data, has)
		card.Write(iblink.Management(iblink.Permissive, iblink.Permissive, 0, mad, guid))
	}
}

func TestInfinibandSuite(t *testing.T) {
	programs := ibPrograms(t)
	suite(t, func(t *testing.T) *driven {
		return one(t, "infiniband", "ib", twoRails, "--ibsim", programs["IBSIM"], "--umad2sim", programs["UMAD2SIM"],
			"--opensm", programs["OPENSM"])
	}, fabricapi.FaultAct{Network: "ib", Fault: fabric.Fault{Kind: fabric.ManagerCrash}}, "")
}
