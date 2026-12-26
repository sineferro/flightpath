// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sineferro/flightpath/internal/gate"
	"github.com/sineferro/flightpath/program"
)

const socketScheme = "unix:" // before the path of a socket, where an address may be one

// listenAPI listens for the operator API, and gives the address with the port that was picked. It does so before a network
// starts, so that whatever is wrong with the address is told then, and no other program has it meanwhile.
func listenAPI(ctx context.Context, address string, plain bool) (net.Listener, string, error) {
	path, is := strings.CutPrefix(address, socketScheme)
	switch {
	case is && !plain:
		return nil, "", usage("--listen at a socket is for this computer alone, and takes no --cert")
	case is && !filepath.IsAbs(path):
		return nil, "", usage("--listen " + socketScheme + "/path has the whole path of the socket")
	case is:
		l, err := listenSocket(ctx, path)
		return l, address, program.Usage.Of(err)
	}
	if _, err := netip.ParseAddrPort(address); err != nil {
		return nil, "", program.Usagef("--listen: %q is not IP:PORT, as 127.0.0.1:8440 is", address)
	}
	if err := gate.CheckAddress(address, plain); err != nil {
		return nil, "", program.Usagef("--listen: %w", err)
	}
	l, err := gate.Listen(ctx, address)
	if err != nil {
		return nil, "", program.Usage.Of(err)
	}
	return l, l.Addr().String(), nil
}

// listenSocket is for this user alone.
func listenSocket(ctx context.Context, path string) (net.Listener, error) {
	if err := vacate(ctx, path); err != nil {
		return nil, err
	}
	l, err := new(net.ListenConfig).Listen(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// vacate removes a socket at which nobody listens, as a program that was killed leaves one.
func vacate(ctx context.Context, path string) error {
	is, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if is.Mode()&fs.ModeSocket == 0 {
		return fmt.Errorf("%s is there, and is no socket: give another path", path)
	}
	c, err := new(net.Dialer).DialContext(ctx, "unix", path)
	if err == nil {
		c.Close()
		return fmt.Errorf("another process has the socket %s: stop it, or give another path", path)
	} else if errors.Is(err, syscall.ECONNREFUSED) {
		return os.Remove(path)
	}
	return err
}
