// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"strings"

	"github.com/sineferro/libhootl/net/listen"
	"github.com/sineferro/libhootl/net/tlsfiles"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

// ErrPlain is an API without a certificate that others than this computer would reach.
var ErrPlain = errors.New("without a certificate it is IP:PORT of a loopback address, as it is in plain text")

// CheckAddress says whether an address is IP:PORT, which is of loopback for an API in plain text. Such an API has no unix
// socket, as its clients dial it by TCP.
func CheckAddress(address string, plain bool) error {
	err := listen.Check(address, !plain)
	switch socket := strings.HasPrefix(address, "unix:"); {
	case plain && (socket || err != nil):
		return ErrPlain
	case socket || err != nil:
		return errAddress
	}
	return nil
}

var errAddress = errors.New("it is IP:PORT")

// Settle picks the port of an address with the port 0, so that it is the same each time that an enclosure gets power, and finds
// out at once whether it is free.
func Settle(address string, plain bool) (string, error) {
	if err := CheckAddress(address, plain); err != nil {
		return "", err
	}
	l, err := listen.At(address, !plain)
	if err != nil {
		return "", err
	}
	return l.Addr().String(), l.Close()
}

// TLS is that of a server with these files, which are read again for each connection, and nil where they name no certificate.
func TLS(files tlsfiles.Files, log *slog.Logger) (*tls.Config, error) {
	if files.Cert == "" {
		return nil, nil //nolint:nilnil // plain text
	}
	return tlsfiles.Server(files, nil, func(err error) {
		log.Warn("a certificate or key that was renewed cannot be used: the last one stays", "error", err)
	})
}

// follow is Gate.Serve by the power alone.
func follow(ctx context.Context, src fabric.Source, enclosure, address string, began func(),
	serve func(context.Context, net.Listener) error) error {
	group, ctx := held.New(ctx)
	defer group.End()
	ended := make(chan error, 1)
	var stop context.CancelFunc
	for first := true; ; first = false {
		state, changed := src.State()
		switch on := state.Enclosures[enclosure].Powered; {
		case on && stop == nil:
			l, err := listen.At(address, true) // Settle has checked who may reach it
			if err != nil {
				return err
			}
			var powered context.Context
			powered, stop = context.WithCancel(ctx)
			group.Go(func() { ended <- held.Call(func() error { return serve(powered, l) }) })
		case !on && stop != nil:
			stop()
			stop = nil
			if err := <-ended; err != nil {
				return err
			}
		}
		if first {
			began()
		}
		select {
		case <-changed:
		case err := <-ended:
			stop()
			return err
		case <-ctx.Done():
			if stop == nil {
				return nil
			}
			stop()
			return <-ended
		}
	}
}
