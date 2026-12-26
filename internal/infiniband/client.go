// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"

	"github.com/sineferro/flightpath/internal/infiniband/wire"
)

// What ibsim's clients say to it, by its header ibsim.h: control messages, each with an answer, and datagrams.
const (
	simMagic    = 0xdeadbeef
	simConnect  = 1
	controlHead = 16
	controlSize = controlHead + 64

	requestHead = 32
	requestSize = requestHead + wire.MADSize

	// ibsim takes it for a process. No process has such a number.
	firstClient = 1 << 30
)

var errRefused = errors.New("ibsim refuses flightpath")

// client is one of ibsim's, at an adapter's port. ibsim waits for one that does not receive, and so does the whole fabric.
type client struct {
	control, data *net.UnixConn
	number        uint32
}

// request is a datagram with its way.
type request struct {
	lid  uint16 // of the other end
	pair uint32 // that it comes to
	mad  []byte
}

func simName(socket, which string, number any) *net.UnixAddr {
	// The zero at the end is a part of ibsim's names.
	return &net.UnixAddr{Net: "unixgram", Name: fmt.Sprintf("@%s:%s%v\x00", socket, which, number)}
}

// controls is for control messages alone, and takes no place.
func controls(socket string, id uint32) (*client, error) {
	control, err := net.DialUnix("unixgram", simName(socket, "ctl", id), simName(socket, "ctl", ""))
	return &client{control: control}, err
}

// connect takes a place. One that is asked gets the questions of others to the port, which are for one client only.
func connect(socket string, n *node, id uint32, asked bool) (*client, error) {
	c, err := controls(socket, id)
	if err != nil {
		return nil, err
	}
	data, err := net.ListenUnixgram("unixgram", simName(socket, "in", id))
	if err != nil {
		c.close()
		return nil, err
	}
	c.data = data
	hello := make([]byte, controlSize-controlHead)
	binary.NativeEndian.PutUint32(hello, id)
	if asked {
		binary.NativeEndian.PutUint32(hello[8:], 1)
	}
	copy(hello[12:43], n.id())
	answer, err := c.ask(simConnect, hello)
	if err != nil {
		c.close()
		return nil, err
	}
	c.number = binary.NativeEndian.Uint32(answer)
	// It has to be this very socket, which ibsim knows, so it is no Dial.
	var refused error
	raw, err := data.SyscallConn()
	if err == nil {
		err = raw.Control(func(fd uintptr) {
			refused = syscall.Connect(int(fd), &syscall.SockaddrUnix{Name: simName(socket, "out", c.number).Name})
		})
	}
	if err = errors.Join(err, refused); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *client) close() {
	c.control.Close()
	if c.data != nil {
		c.data.Close()
	}
}

// ask waits for as long as ibsim takes, until close. So an answer is never taken for one to a later question.
func (c *client) ask(kind uint32, content []byte) ([]byte, error) {
	m := make([]byte, controlSize)
	for i, v := range []uint32{simMagic, c.number, kind, controlSize - controlHead} {
		binary.NativeEndian.PutUint32(m[4*i:], v)
	}
	copy(m[controlHead:], content)
	if _, err := c.control.Write(m); err != nil {
		return nil, err
	}
	n, err := c.control.Read(m)
	if err != nil {
		return nil, err
	}
	if n != controlSize || binary.NativeEndian.Uint32(m[8:]) != kind {
		return nil, errRefused
	}
	return m[controlHead:], nil
}

// send gives ibsim a datagram for a LID, from a queue pair.
func (c *client) send(lid uint16, from uint32, mad []byte) error {
	m := make([]byte, requestSize)
	binary.BigEndian.PutUint16(m, lid)
	if lid == wire.Permissive {
		binary.BigEndian.PutUint16(m[4:], lid) // else the answer has no way back
	}
	binary.BigEndian.PutUint32(m[8:], pairOf(mad))
	binary.BigEndian.PutUint32(m[12:], from)
	binary.BigEndian.PutUint64(m[24:], wire.MADSize)
	copy(m[requestHead:], mad)
	_, err := c.data.Write(m)
	return err
}

// pairOf is the queue pair that a datagram's class is on.
func pairOf(mad []byte) uint32 {
	if mad[1] == 0x01 || mad[1] == 0x81 {
		return 0
	}
	return 1
}

// receive waits for the next datagram, and passes over what ibsim gives back as it could not be delivered.
func (c *client) receive() (request, error) {
	for m := make([]byte, requestSize+1); ; {
		n, err := c.data.Read(m)
		if err != nil {
			return request{}, err
		}
		if n == requestSize && binary.BigEndian.Uint32(m[16:]) == 0 {
			return request{lid: binary.BigEndian.Uint16(m[4:]), pair: binary.BigEndian.Uint32(m[8:]),
				mad: m[requestHead:requestSize]}, nil
		}
	}
}
