// SPDX-License-Identifier: Apache-2.0

// Package credentials reads the files of tokens, certificates and keys that an API is given.
package credentials

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
	"time"
)

// ErrOpen is the file of a secret that others than its owner can read or write.
var ErrOpen = errors.New("is open to its group or others")

// Closed gives ErrOpen for the file of a secret that others can read or write, unless insecure takes it all the same.
func Closed(file string, insecure bool) error {
	if insecure {
		return nil
	}
	is, err := os.Stat(file)
	if err != nil {
		return err
	}
	if of, known := is.Sys().(*syscall.Stat_t); !known || !closed(is.Mode(), of.Uid) {
		return fmt.Errorf("%s %w: chmod 600", file, ErrOpen)
	}
	return nil
}

// Token reads the file of a token, which is closed to others or insecure takes it all the same.
func Token(file string, insecure bool) (string, error) {
	if err := Closed(file, insecure); err != nil {
		return "", err
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", fmt.Errorf("there is no token in %s", file)
	}
	return token, nil
}

// closed says whether only its owner reads and writes a file. The group of one that is root's may read it, as Kubernetes has no
// other way to give a Secret to who is not root.
func closed(mode fs.FileMode, owner uint32) bool {
	others := mode.Perm() & 0o077
	return others == 0 || others == 0o040 && owner == 0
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
