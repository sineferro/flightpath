// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// alarm is a timer of the system. Go's own are up to a millisecond late, which is as long as a buffer takes to empty at 130 MB/s.
type alarm struct {
	file *os.File
	raw  syscall.RawConn
}

func newAlarm() (*alarm, error) {
	fd, err := unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	a := &alarm{file: os.NewFile(uintptr(fd), "timer")}
	a.raw, err = a.file.SyscallConn()
	return a, err
}

// set has it go off once, after d.
func (a *alarm) set(d time.Duration) error {
	var refused error
	err := a.raw.Control(func(fd uintptr) {
		at := unix.ItimerSpec{Value: unix.NsecToTimespec(int64(max(d, 1)))}
		refused = unix.TimerfdSettime(int(fd), 0, &at, nil)
	})
	return errors.Join(err, refused)
}

// wait is until it goes off, or with an error until close.
func (a *alarm) wait() error {
	_, err := a.file.Read(make([]byte, 8))
	return err
}

func (a *alarm) close() { a.file.Close() }
