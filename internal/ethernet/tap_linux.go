// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"errors"
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// openTap takes a tap that is there. With the right to it the kernel would make one, which nothing leads to.
func openTap(name string) (conn, error) {
	tap, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("there is no tap %s", name)
	}
	if tap.Flags&net.FlagUp == 0 {
		return nil, fmt.Errorf("the tap %s is down", name)
	}
	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("/dev/net/tun: %w", err)
	}
	request, err := unix.NewIfreq(name)
	if err == nil {
		request.SetUint16(unix.IFF_TAP | unix.IFF_NO_PI)
		err = unix.IoctlIfreq(fd, unix.TUNSETIFF, request)
	}
	if err == nil {
		return os.NewFile(uintptr(fd), name), nil //nolint:gosec // it is no negative number
	}
	unix.Close(fd) //nolint:errcheck // nothing was written
	switch {
	case errors.Is(err, unix.EBUSY):
		return nil, fmt.Errorf("another process has the tap %s: stop it, or give another tap", name)
	case errors.Is(err, unix.EPERM):
		return nil, fmt.Errorf("the tap %s is not this user's", name)
	}
	return nil, fmt.Errorf("%s is no tap of one queue: %w", name, err)
}
