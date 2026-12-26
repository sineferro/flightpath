// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/sineferro/flightpath/internal/nmxc/pb"
	"github.com/sineferro/flightpath/internal/standin"
	"github.com/sineferro/flightpath/program"
)

// issued is a certificate and its key, in two files too.
type issued struct {
	*x509.Certificate
	private   *ecdsa.PrivateKey
	cert, key string
}

// issue makes one that by signed, or itself where that is nil. It lasts an hour where the template does not say.
func issue(t *testing.T, by *issued, template x509.Certificate) *issued {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	made := &issued{private: private}
	template.SerialNumber = big.NewInt(1)
	if template.NotAfter.IsZero() {
		template.NotAfter = time.Now().Add(time.Hour)
	}
	if by == nil {
		by = &issued{Certificate: &template, private: private}
	}
	signed, err := x509.CreateCertificate(rand.Reader, &template, by.Certificate, private.Public(), by.private)
	if err != nil {
		t.Fatal(err)
	}
	if made.Certificate, err = x509.ParseCertificate(signed); err != nil {
		t.Fatal(err)
	}
	secret, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	made.cert, made.key = pemFile(t, "CERTIFICATE", signed), pemFile(t, "PRIVATE KEY", secret)
	return made
}

func pemFile(t *testing.T, kind string, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func authority(t *testing.T) *issued {
	t.Helper()
	return issue(t, nil, x509.Certificate{IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign})
}

func TestServeWithTLS(t *testing.T) {
	ca := authority(t)
	server := issue(t, ca, x509.Certificate{IPAddresses: []net.IP{netip.MustParseAddrPort(standin.OwnAddress()).Addr().AsSlice()},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	// A client is known by a URI alone, as a workload of Kubernetes is.
	client := x509.Certificate{URIs: []*url.URL{{Scheme: "spiffe", Host: "example", Path: "/client"}},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	known, stranger := issue(t, ca, client), issue(t, authority(t), client)
	for _, c := range []struct {
		name    string
		more    []string
		answers map[*issued]bool // nil for a client without a certificate
	}{
		{"any client", nil, map[*issued]bool{nil: true}},
		{"known clients", []string{"--nmxc-client-ca", ca.cert}, map[*issued]bool{nil: false, stranger: false, known: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := one(t, "nvlink", "nvl", threeHosts("nvl", "NVLink", 2), append(c.more,
				"--nmxc-cert", server.cert, "--nmxc-key", server.key)...)
			d.start()
			for with, answers := range c.answers {
				config := &tls.Config{RootCAs: x509.NewCertPool()}
				config.RootCAs.AddCert(ca.Certificate)
				if with != nil {
					// In Certificates it would not be sent where the server names another CA.
					config.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
						return &tls.Certificate{Certificate: [][]byte{with.Raw}, PrivateKey: with.private}, nil
					}
				}
				conn, err := grpc.NewClient(d.at["nvl"].NMXC, grpc.WithTransportCredentials(credentials.NewTLS(config)))
				if err != nil {
					t.Fatal(err)
				}
				list, err := pb.NewNMX_ControllerClient(conn).GetGpuInfoList(standin.Context(t), &pb.GetGpuInfoListRequest{})
				conn.Close()
				if answers && (err != nil || len(list.GpuInfoList) != 3) || !answers && status.Code(err) != codes.Unavailable {
					t.Errorf("a client with %+v: %v, %v", with, list, err)
				}
			}
		})
	}
}

func TestCertificateFiles(t *testing.T) {
	good, other := issue(t, nil, x509.Certificate{}), issue(t, nil, x509.Certificate{})
	old := issue(t, nil, x509.Certificate{NotAfter: time.Now().Add(-time.Hour)})
	const nowhere = "/nowhere/pem"
	broken := pemFile(t, "CERTIFICATE", []byte("not one"))
	bundle := filepath.Join(t.TempDir(), "bundle")
	var both []byte
	for _, path := range []string{good.cert, old.cert} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		both = append(both, b...)
	}
	if err := os.WriteFile(bundle, both, 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"nvlink", networkFile(t, "nvl.yaml", threeHosts("nvl", "NVLink", 2)), "--dir", t.TempDir()}
	for _, c := range []struct {
		cert, key, ca string
		code          program.Code
		file, says    string
	}{
		{good.cert, "", "", program.Usage, "", "[nmxc-cert nmxc-key]"},
		{"", good.key, "", program.Usage, "", "[nmxc-cert nmxc-key]"},
		{"", "", good.cert, program.Usage, "", "--nmxc-client-ca: it is for a server that has a certificate"},
		{nowhere, good.key, "", program.Usage, nowhere, "no such file"},
		{broken, good.key, "", program.Usage, broken, "a certificate in"},
		{good.key, good.key, "", program.Usage, good.key, "no certificate"},
		{old.cert, old.key, "", program.Usage, old.cert, "expired"},
		{good.cert, nowhere, "", program.Usage, nowhere, "no such file"},
		{good.cert, other.key, "", program.Usage, other.key, "does not match"},
		{good.cert, good.key, nowhere, program.Usage, nowhere, "no such file"},
		{good.cert, good.key, broken, program.Usage, broken, "a certificate in"},
		{good.cert, good.key, good.key, program.Usage, good.key, "no certificate"},
		{good.cert, good.key, bundle, program.Usage, bundle, "expired"},
	} {
		line := args[:len(args):len(args)]
		for flag, path := range map[string]string{"--nmxc-cert": c.cert, "--nmxc-key": c.key, "--nmxc-client-ca": c.ca} {
			if path != "" {
				line = append(line, flag, path)
			}
		}
		// One that serves after all is stopped.
		ctx, cancel := context.WithCancel(t.Context())
		var stderr strings.Builder
		code := run(ctx, line, writer(func(b []byte) { cancel() }), &stderr)
		cancel()
		if got := stderr.String(); code != c.code || !strings.Contains(got, c.file) || !strings.Contains(got, c.says) {
			t.Errorf("%+v: %d, %q", c, code, got)
		}
	}
}

type writer func([]byte)

func (w writer) Write(b []byte) (int, error) { w(b); return len(b), nil }
