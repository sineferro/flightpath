// SPDX-License-Identifier: Apache-2.0

// Package credentials reads the files of tokens, certificates and keys that an API is given.
package credentials

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sineferro/libhootl/files/secret"
)

// Token reads the file of a token that others gave out, so it may be shorter than one of this program's. The file is closed to
// others, or insecure takes it all the same.
func Token(file string, insecure bool) (string, error) {
	b, err := secret.Files{TakeOpen: insecure}.Read(file, secret.MaxFile)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", fmt.Errorf("there is no token in %s", file)
	}
	return token, nil
}

// Clients is the CA that signs the clients' certificates, nil where they need none.
func Clients(file string) (*x509.CertPool, error) {
	if file == "" {
		return nil, nil //nolint:nilnil // no file is no CA
	}
	signers, err := read(file)
	if err != nil {
		return nil, err
	}
	all := x509.NewCertPool()
	for _, signer := range signers {
		all.AddCert(signer)
	}
	return all, nil
}

// KeyPair is a server's certificate, none where no file is given.
func KeyPair(cert, key string) ([]tls.Certificate, error) {
	if cert == "" {
		return nil, nil
	}
	if _, err := read(cert); err != nil {
		return nil, err
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, fmt.Errorf("the key %s of %s: %w", key, cert, err)
	}
	return []tls.Certificate{pair}, nil
}

// read is there as Go's own readers of such a file name no file, pass over what is broken and take what has expired.
func read(file string) (all []*x509.Certificate, err error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	for block, rest := pem.Decode(b); block != nil; block, rest = pem.Decode(rest) {
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("a certificate in %s: %w", file, err)
		}
		if time.Now().After(c.NotAfter) {
			return nil, fmt.Errorf("a certificate in %s expired at %s", file, c.NotAfter.Format(time.RFC3339))
		}
		all = append(all, c)
	}
	if all == nil {
		return nil, fmt.Errorf("there is no certificate in %s, as PEM", file)
	}
	return all, nil
}
