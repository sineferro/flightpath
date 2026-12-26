// SPDX-License-Identifier: Apache-2.0

package gate

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

// Listen is at the address as it is written: net would take 0.0.0.0 for every address of IPv6 too, and call it [::].
func Listen(ctx context.Context, address string) (net.Listener, error) {
	network := "tcp"
	if at, err := netip.ParseAddrPort(address); err == nil && at.Addr().Is4() {
		network = "tcp4"
	}
	return new(net.ListenConfig).Listen(ctx, network, address)
}

// ErrPlain is an API without a certificate that others than this computer would reach.
var ErrPlain = errors.New("without a certificate it is IP:PORT of a loopback address, as it is in plain text")

// CheckAddress says whether an address is host:port with an IP address, which is of loopback for an API in plain text.
func CheckAddress(address string, plain bool) error {
	at, err := netip.ParseAddrPort(address)
	switch {
	case plain && (err != nil || !at.Addr().IsLoopback()):
		return ErrPlain
	case err != nil:
		return errAddress
	}
	return nil
}

var errAddress = errors.New("it is IP:PORT")

// Settle picks the port of an address with the port 0, so that it is the same each time that an enclosure gets power, and finds
// out at once whether it is free.
func Settle(ctx context.Context, address string, plain bool) (string, error) {
	if err := CheckAddress(address, plain); err != nil {
		return "", err
	}
	l, err := Listen(ctx, address)
	if err != nil {
		return "", err
	}
	return l.Addr().String(), l.Close()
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
			l, err := Listen(ctx, address)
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
