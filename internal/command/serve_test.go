// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/network"
)

// networkFile writes a file of a network, and gives its path.
func networkFile(t *testing.T, name, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// openFile is the file of a token that others can read.
func openFile(t *testing.T) string {
	file := networkFile(t, "open", "0123456789abcdef\n")
	if err := os.Chmod(file, 0o604); err != nil { // root's own may be 0640
		t.Fatal(err)
	}
	return file
}

func TestWire(t *testing.T) {
	const nvl = "apiVersion: flightpath/v0\nkind: Network\ntechnology: NVLink\nlanes: 2\n" +
		"adapters: [{rail: 1, plane: 1}, {rail: 1, plane: 2}, {rail: 2, plane: 1}]\nhosts: {tray: {}}\n" +
		"switches: {nvl-sw: {level: 1, plane: 1, ports: 4}}\ncables: [{a: tray/gpu0-nvlink0, b: nvl-sw/p2},\n" +
		"  {a: tray/gpu0-nvlink1, b: nvl-sw/p3}, {a: tray/gpu1-nvlink0, b: nvl-sw/p1}]\n"
	const planes = "apiVersion: flightpath/v0\nkind: Network\ntechnology: Ethernet 25\nlanes: 1\n" +
		"adapters: [{plane: 1}, {plane: 2}]\n" +
		"hosts: {tray: {}}\nswitches: {sw: {level: 1, plane: 1, ports: 2}, sx: {level: 1, plane: 2, ports: 2}}\n" +
		"cables: [{a: tray/eth0, b: sw/swp1}, {a: tray/eth1, b: sx/swp2}]\n"
	nvlink, err := readNetwork(networkFile(t, "nvl.yaml", nvl))
	if err != nil {
		t.Fatal(err)
	}
	all := []wired{nvlink}
	names := func(all []wired) (got []string) {
		links, ports, _ := wire(all)
		for _, l := range links {
			if !l.Up || !ports[l.A] || !ports[l.B] {
				t.Errorf("%+v is out, or at no port", l)
			}
			got = append(got, l.A.Enclosure+"/"+l.A.Port+" "+l.B.Enclosure+"/"+l.B.Port)
		}
		return got
	}
	alone := []string{"tray/gpu0-nvlink0 nvl-sw/p2", "tray/gpu0-nvlink1 nvl-sw/p3", "tray/gpu1-nvlink0 nvl-sw/p1"}
	if got := names(all); !reflect.DeepEqual(got, alone) {
		t.Errorf("%q, want %q", got, alone)
	}
	eth, err := readNetwork(networkFile(t, "mgmt.yaml", planes))
	if err != nil {
		t.Fatal(err)
	}
	gpu, err := readNetwork(networkFile(t, "gpu.yaml", strings.NewReplacer("Ethernet 25", "NVLink",
		"eth", "gpu0-nvlink", "swp", "p").Replace(planes)))
	want := []string{"tray/gpu0-nvlink0 sw/p1", "tray/gpu0-nvlink1 sx/p2"}
	if got := names([]wired{gpu}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("a GPU without a rail: %q, %v", got, err)
	}
	both := slices.Concat(alone, []string{"tray/eth0 sw/swp1", "tray/eth1 sx/swp2"})
	if got := names(append(all, eth)); !reflect.DeepEqual(got, both) {
		t.Errorf("%q, want %q", got, both)
	}
	if _, ports, _ := wire(all); len(ports) != 7 || !ports[fabric.End{Enclosure: "nvl-sw", Port: "p4"}] {
		t.Error("the ports are", ports)
	}
}

// Whoever drives it finds the cables and the power of the last run, however that ended, and is told that it was another.
func TestServeGoesOn(t *testing.T) {
	t.Parallel()
	d := drive(t, false)
	d.start()
	first := d.status()
	if first["valid"] != true {
		t.Fatal("at first it is", first["why"])
	}
	for _, act := range [][2]string{
		{"path", `{"path": "host-1/hca0", "out": true}`}, {"link", `{"link": "host-1/eth0", "to": "mgmt-leaf-1/swp4"}`},
		{"link", `{"link": "host-2/eth0", "delay": "250ms"}`}, {"feed", `{"feed": "host-3", "on": false}`},
		{"fault", `{"network": "compute", "kind": "manager-crash", "on": true}`},
	} {
		d.act(act[0], act[1])
	}
	facts := d.status()["facts"]
	goes := func(how string, want ...any) object {
		t.Helper()
		d.start()
		now := d.status()
		if !reflect.DeepEqual(now["facts"], facts) || !reflect.DeepEqual(now["why"], append([]any{}, want...)) {
			t.Errorf("%s: it is %v\n%v\nand was\n%v", how, now["why"], now["facts"], facts)
		}
		if faults := now["networks"].(object)["compute"].(object)["faults"].([]any); len(faults) > 0 {
			t.Errorf("%s: there are the faults %v", how, faults)
		}
		return now
	}
	d.end(syscall.SIGKILL)
	now := goes("after a kill", "cut-short", "new-run")
	d.does("POST", "/v0/accept", fmt.Sprintf(`{"run": %q, "seq": %v}`, now["run"], now["seq"]))
	waits := d.later("facts-path", `{"path": "host-2/eth0", "out": true}`, "1000s")
	d.end(syscall.SIGTERM)
	goes("after it was stopped", "dropped", "new-run")
	kinds := map[any]any{}
	for _, e := range d.does("GET", "/v0/changes", "")["changes"].([]any) {
		kinds[e.(object)["kind"]] = e.(object)["value"]
	}
	_, resumed := kinds["resumed"]
	if text, _ := kinds["dropped"].(string); !strings.Contains(text, `"host-2/eth0"`) ||
		!strings.Contains(text, fmt.Sprintf(`"id":%v`, waits)) || !resumed {
		t.Error("the events are", kinds)
	}
	d.end(syscall.SIGTERM)

	refused := func(want string) {
		t.Helper()
		var stdout, stderr strings.Builder
		if code := run(standin.Context(t), d.args, &stdout, &stderr); code != exitcode.Usage || stdout.Len() > 0 ||
			!strings.Contains(stderr.String(), want) || !strings.Contains(stderr.String(), "--fresh") {
			t.Errorf("%d, %q; want %s", code, stderr.String(), want)
		}
	}
	all := d.args
	d.args = all[:len(all)-1]
	refused("other networks or cables")
	kept := filepath.Join(d.args[2], "kept.json")
	text, err := os.ReadFile(kept)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(kept, text[:len(text)/2], 0o600)
	d.args = all
	refused("damaged")

	partitions := filepath.Join(d.args[2], "compute", "partitions.json")
	os.WriteFile(partitions, []byte("none"), 0o600)
	d.args = slices.Concat(all, []string{"--fresh"})
	d.start()
	if now := d.status(); now["valid"] != true || !reflect.DeepEqual(now["facts"], first["facts"]) {
		t.Errorf("anew it is %v\n%v", now["why"], now["facts"])
	}
	var stderr strings.Builder
	if code := run(standin.Context(t), d.args, io.Discard, &stderr); code != exitcode.Usage ||
		!strings.Contains(stderr.String(), "another process has the directory "+d.args[2]+
			": stop it, or give another directory") {
		t.Errorf("a second one in the directory: %d, %q", code, stderr.String())
	}
	if _, err := os.Stat(kept); err != nil {
		t.Error("the second one began anew under the first:", err)
	}
}

// Whoever cannot have the directory is told of another process only where there is one.
func TestADirectoryThatCannotBeLocked(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may read every directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	_, err := (&serveConfig{dir: dir}).enter()
	if exitcode.Of(err) != exitcode.Usage || !errors.Is(err, fs.ErrPermission) ||
		strings.Contains(err.Error(), "another process") {
		t.Error(err)
	}
}

// The operator API is where the options say, with the token of its file, which the next run has too. Both that file and the
// certificate may be replaced while it runs.
func TestTheOperatorAPI(t *testing.T) {
	t.Parallel()
	dir := isolate.SocketDir(t)
	ca := authority(t)
	own := issue(t, ca, x509.Certificate{IPAddresses: []net.IP{net.IPv4zero}})
	for _, c := range []struct {
		name   string
		more   []string
		serves string // how its address begins, or "" where it is refused
		code   exitcode.Code
		says   string
	}{
		{"by itself", nil, "http://127.0.0.1:", 0, ""},
		{"a file of the token", []string{"--token-file", filepath.Join(dir, "mine")}, "http://127.0.0.1:", 0, ""},
		{"a socket", []string{"--listen", "unix:" + filepath.Join(dir, "api")}, "unix:" + filepath.Join(dir, "api"), 0, ""},
		{"a certificate, for other computers too", []string{"--listen", "0.0.0.0:0", "--cert", own.cert, "--key", own.key},
			"https://0.0.0.0:", 0, ""},
		{"other computers in plain text", []string{"--listen", "0.0.0.0:0"}, "", exitcode.Usage,
			"other computers can reach this address: give a certificate"},
		{"a file that others can read", []string{"--token-file", openFile(t)}, "", exitcode.Refused,
			"is open to its group or others: chmod 600, or give --insecure-files"},
		{"no token in the file", []string{"--token-file", networkFile(t, "token", "short\n")}, "", exitcode.Usage,
			"at least 16 characters"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := drive(t, true)
			d.args = append(d.args, c.more...)
			if c.serves == "" {
				var stdout, stderr strings.Builder
				if code := run(standin.Context(t), d.args, &stdout, &stderr); code != c.code || stdout.Len() > 0 ||
					!strings.Contains(stderr.String(), c.says) {
					t.Errorf("%d, %q, %q; want %d, %q", code, stdout.String(), stderr.String(), c.code, c.says)
				}
				return
			}
			tls := strings.HasPrefix(c.serves, "https")
			if tls {
				d.trusted = ca
			}
			log := new(await.Output)
			d.log = log
			d.start()
			first := d.token
			if is, err := os.Stat(d.ready.TokenFile); err != nil || is.Mode() != 0o600 ||
				!strings.HasPrefix(d.ready.API, c.serves) {
				t.Errorf("%+v, and the token's file is %v, %v", d.ready, is, err)
			}
			d.end(syscall.SIGTERM)
			d.start()
			if d.token != first {
				t.Error("the next run has another token")
			}
			answers := func(token string, want int) {
				t.Helper()
				d.token = token
				if code, _ := d.send("GET", "/v0/status", ""); code != want {
					t.Errorf("with the token %q: %d, want %d", token, code, want)
				}
			}
			const second = "another-token-of-the-api"
			answers(second, http.StatusUnauthorized)
			replace(t, d.ready.TokenFile, networkFile(t, "token", second+"\n"))
			answers(first, http.StatusUnauthorized)
			answers(second, http.StatusOK)
			replace(t, d.ready.TokenFile, networkFile(t, "token", "short\n"))
			answers(second, http.StatusOK)
			log.Await(t, "the operator API's token stays as it was")
			if !tls {
				return
			}
			d.trusted = authority(t)
			next := issue(t, d.trusted, x509.Certificate{IPAddresses: []net.IP{net.IPv4zero}})
			replace(t, own.cert, next.cert)
			replace(t, own.key, next.key)
			d.trust()
			answers(second, http.StatusOK)
		})
	}
}

// replace puts a file in the place of another at once.
func replace(t *testing.T, path, by string) {
	t.Helper()
	b, err := os.ReadFile(by)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.WriteFile(path+".new", b, 0o600), os.Rename(path+".new", path)); err != nil {
		t.Fatal(err)
	}
}

// The API is at a socket that is this user's alone, and the next run takes the place of one that was killed.
func TestServeAtASocket(t *testing.T) {
	t.Parallel()
	d := drive(t, true)
	path := filepath.Join(filepath.Dir(d.args[2]), "api")
	d.args = append(d.args, "--listen", "unix:"+path)
	d.start()
	if is, err := os.Stat(path); err != nil || is.Mode() != fs.ModeSocket|0o600 {
		t.Fatal(is, err)
	}
	var stderr strings.Builder
	args := append([]string{}, d.args...)
	args[2] = t.TempDir()
	if code := run(standin.Context(t), args, &stderr, &stderr); code != exitcode.Usage ||
		!strings.Contains(stderr.String(), path+": another program has the socket open") {
		t.Errorf("a second one ended with %d, %s", code, &stderr)
	}
	d.end(syscall.SIGKILL)
	if _, err := os.Lstat(path); err != nil {
		t.Fatal("a killed one leaves its socket:", err)
	}
	gone := func(when string) {
		t.Helper()
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Error(when, "the socket is there:", err)
		}
	}
	d.start()()
	gone("at its end")
	stderr.Reset()
	if code := run(standin.Context(t), append(d.args, "--tap", "x"), io.Discard, &stderr); code != exitcode.Usage {
		t.Errorf("without a network it ended with %d, %s", code, &stderr)
	}
	gone("after a start that was refused")
}

func TestServeRefuses(t *testing.T) {
	file := func(name, technology string) string {
		return networkFile(t, name, threeHosts(strings.ToLower(strings.TrimSuffix(name, ".yaml")), technology, 1))
	}
	eth := file("mgmt.yaml", "Ethernet 25")
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	short := networkFile(t, "token", "short\n")
	called := networkFile(t, "called.yaml", strings.NewReplacer("host-{1..3}", "tray-{1..3}", "nvl-leaf-1", "host-3").
		Replace(threeHosts("nvl", "NVLink", 1)))
	broken := networkFile(t, "broken.yaml", "apiVersion: flightpath/v0\nkind: Site\nzz: 1\n")
	for _, c := range []struct {
		args []string
		code exitcode.Code
		says string
	}{
		{nil, exitcode.Usage, "requires at least 1 arg"},
		{[]string{broken}, exitcode.Usage, broken + ` has the wrong kind: line 2: /kind: "Site", expected Network`},
		{[]string{eth, file("storage.yaml", "Ethernet 100")}, exitcode.Usage, "both of ethernet"},
		{[]string{eth, networkFile(t, "nvl.yaml", threeHosts("mgmt", "NVLink", 1))}, exitcode.Usage,
			"nvl.yaml each have a switch mgmt-leaf-1: change one"},
		{[]string{eth, called}, exitcode.Usage, "called.yaml has the switch host-3, and " + eth + " a host of that name"},
		{[]string{called, eth}, exitcode.Usage, "called.yaml has the switch host-3, and " + eth + " a host of that name"},
		{[]string{file("Upper.yaml", "Ethernet 25")}, exitcode.Usage, "its name from its file"},
		{[]string{file("token.yaml", "Ethernet 25")}, exitcode.Usage,
			"token would have its directory where the API's token is"},
		{[]string{file("ib.yaml", "NDR")}, exitcode.Usage, "--ibsim"},
		{[]string{file("ib.yaml", "XDR"), "--ibsim", "x", "--umad2sim", "x", "--opensm", "x"}, exitcode.Usage, "EDR, HDR or NDR"},
		{[]string{file("odd.yaml", "Tin cans")}, exitcode.Usage, "Tin cans"},
		{[]string{eth, "--listen", taken.Addr().String()}, exitcode.Usage, "address already in use"},
		{[]string{eth, "--client-ca", short}, exitcode.Usage, "needs a certificate of the server too"},
		{[]string{eth, "--cert", short, "--key", short, "--client-ca", ""}, exitcode.Usage, "--client-ca is given and empty"},
		{[]string{eth, "--seed", "1", "--nmxc-listen", "127.0.0.1:0"}, exitcode.Usage,
			"--nmxc-listen is for a network of nvlink, and no file has one"},
		{[]string{eth, file("nvl.yaml", "NVLink"), "--routes=false"}, exitcode.Usage, "--routes is for a network of infiniband"},
		{[]string{file("nvl.yaml", "NVLink"), "--tap", "x"}, exitcode.Usage, "--tap is for a network of ethernet"},
	} {
		var stdout, stderr strings.Builder
		code := run(standin.Context(t), append([]string{"serve", "--dir", t.TempDir()}, c.args...), &stdout, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.says) || stdout.Len() > 0 {
			t.Errorf("%v: %d, %q, %q; want %d, %q", c.args, code, stdout.String(), stderr.String(), c.code, c.says)
		}
	}
}

// fails is a network that is up once it runs, and fails when it is told to.
type fails struct {
	up  func()
	now chan struct{}
}

func (f *fails) Run(ctx context.Context) error {
	f.up()
	select {
	case <-f.now:
		return io.ErrUnexpectedEOF
	case <-ctx.Done():
		return nil
	}
}
func (*fails) Fail(context.Context, fabric.Fault) error { return nil }
func (*fails) Mend(context.Context, fabric.Fault) error { return nil }

// A network that was up and failed before the last one was up ends the start.
func TestANetworkFailsWhileAnotherStarts(t *testing.T) {
	first, second := &fails{now: make(chan struct{})}, &fails{}
	in := network.Site{Source: &fabric.Cables{}}
	a, ofA := network.New(in, first, nil)
	b, ofB := network.New(in, second, nil)
	first.up = ofA.Up
	second.up = func() { // once the first is up, and has failed
		for failed := false; ; {
			is, changed := a.Status()
			if is.Phase == network.Up && !failed {
				failed = true
				close(first.now)
			} else if is.Phase == network.Failed {
				break
			}
			await.Within(t, changed, "the first is up and fails")
		}
		ofB.Up()
	}
	members := []site.Member{{Name: "a", Network: a}, {Name: "b", Network: b}}
	defer closeAll(members)
	if err := startAll(standin.Context(t), members); exitcode.Of(err) != stopped || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("the start ended with %v", err)
	}
}

// A start with --fresh that is refused leaves all that the last run left, and one that is not begins anew.
func TestFreshErasesNothingIfRefused(t *testing.T) {
	eth := networkFile(t, "mgmt.yaml", threeHosts("mgmt", "Ethernet 25", 1))
	ib := networkFile(t, "compute.yaml", threeHosts("compute", "NDR", 4))
	nvl := networkFile(t, "nvl.yaml", threeHosts("nvl", "NVLink", 1))
	short := networkFile(t, "token", "short\n")
	needs := []string{ib, "--ibsim", "x", "--opensm", "x", "--umad2sim"}
	for _, args := range [][]string{
		{"--token-file", short}, {"--token-file", openFile(t)}, {"--listen", "0.0.0.0:0"}, {"--tap", "x"}, {ib},
		append(needs, "none"), append(needs, os.DevNull, "--manager", "x"), append(needs, os.DevNull, "--manager", "x/y"),
		append(needs, os.DevNull, "--data-listen", ":1", "--data-port", "host-1/hca9"),
		append(needs, os.DevNull, "--ufm-listen", "127.0.0.1:0", "--ufm-token-file", "none"),
		{nvl, "--primary", "x"}, {nvl, "--nmxc-listen", "0.0.0.0:0"},
	} {
		dir := t.TempDir()
		left := []string{"compute/partitions.json", "kept.json", "mgmt/x", "nvl/partitions.json"}
		for _, name := range left {
			path := filepath.Join(dir, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("x"), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		var stderr strings.Builder
		code := run(standin.Context(t), slices.Concat([]string{"serve", eth, "--fresh", "--dir", dir}, args), io.Discard, &stderr)
		if code != exitcode.Usage && code != exitcode.Refused {
			t.Errorf("%v: %d, %q", args, code, stderr.String())
		}
		var is []string
		fs.WalkDir(os.DirFS(dir), ".", func(path string, e fs.DirEntry, err error) error {
			if !e.IsDir() && path != "token" {
				is = append(is, path)
			}
			return err
		})
		if !slices.Equal(is, left) {
			t.Errorf("%v: %q are left of %q", args, is, left)
		}
	}
}

// An NVLink domain needs no program of others, and its one is the first switch with a cable. The API is behind a certificate, and
// asks for the client's.
func TestServeNVLinkWithTLS(t *testing.T) {
	ca := authority(t)
	own := issue(t, ca, x509.Certificate{IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}})
	file := networkFile(t, "nvl.yaml", threeHosts("nvl", "NVLink", 2))
	clients := authority(t)
	d := &driven{T: t, trusted: ca, known: issue(t, clients, x509.Certificate{})}
	d.args = []string{"serve", file, "--dir", t.TempDir(), "--cert", own.cert, "--key", own.key, "--client-ca", clients.cert,
		"--nmxc-listen", isolate.Loopback()}
	d.start()
	for _, who := range []*issued{nil, own} {
		config := d.client.Transport.(*http.Transport).TLSClientConfig.Clone()
		if config.Certificates = nil; who != nil {
			config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				is, err := tls.LoadX509KeyPair(who.cert, who.key)
				return &is, err
			}
		}
		stranger := http.Client{Transport: &http.Transport{TLSClientConfig: config}}
		if resp, err := stranger.Get(d.api + "/v0/status"); err == nil {
			t.Errorf("a client with the certificate %v got %d", who, resp.StatusCode)
			resp.Body.Close()
		}
	}
	at := func() (nvl object) { return d.status()["networks"].(object)["nvl"].(object) }
	address := at()["nvlink"].(object)["nmxc"].(string)
	c, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	all, err := pb.NewNMX_ControllerClient(c).GetGpuInfoList(standin.Context(t), &pb.GetGpuInfoListRequest{},
		grpc.WaitForReady(true))
	if err != nil || len(all.GpuInfoList) != 3 {
		t.Error("the GPUs are", all, err)
	}
	d.act("fault", `{"network": "nvl", "kind": "api-down", "on": true}`)
	if faults := at()["faults"].([]any); len(faults) != 1 {
		t.Error("the faults are", faults)
	}
	d.act("feed", `{"feed": "nvl-leaf-1", "on": false}`) // which ends it, as that of the primary switch
	d.after(0, "the end of the fault", func(e object) bool {
		return e["key"] == "nvl/api-down" && e["value"] == "off"
	})
}

func TestTheGraphCanBeOff(t *testing.T) {
	const question = `{"query": "{faults {kind}}"}`
	d := drive(t, true)
	stop := d.start()
	if code, answer := d.call("POST", "/v0/graphql", question); code != 200 {
		t.Error("it is on if not said:", code, answer)
	}
	stop()
	d.args = append(d.args, "--graphql=false")
	defer d.start()()
	d.refused("POST", "/v0/graphql", question, 404, "graphql-off")
	d.refused("GET", "/v0/graphql?query=%7Bfaults%7Bkind%7D%7D", "", 404, "graphql-off")
}
