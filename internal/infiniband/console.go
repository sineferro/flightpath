// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
)

const (
	prompt     = "sim> "
	maxCommand = 126 // and its newline: ibsim takes what is longer as two commands
	maxAnswer  = 1 << 24
	answerIn   = 10 * time.Second
)

var errAnswer = errors.New("ibsim: no answer that can be used")

// console is ibsim's standard input and output. It prints its prompt once for each line that it has done, after what it has to
// say, and that is nothing for a link that it moved.
type console struct {
	in  io.Writer
	out *os.File
	// limit is how long an answer may take.
	limit time.Duration
}

const unsaidPlaces = 10

// Only an ibsim with the patches of third-party says it.
var saidPlaces = regexp.MustCompile(`(?m)^MaxClients += (\d{1,6})$`)

// ready waits until ibsim serves the fabric, and gives how many programs it has a place for. It prints its first prompt before
// it has its sockets, and does no command before it has them.
func (c console) ready() (places int, err error) {
	said, err := c.answer()
	if err != nil {
		return 0, err
	}
	places = unsaidPlaces
	if found := saidPlaces.FindStringSubmatch(said); found != nil {
		places, _ = strconv.Atoi(found[1]) //nolint:errcheck // it has six digits at most
	}
	_, err = c.ask("")
	return places, err
}

func (c console) ask(command string) (string, error) {
	if len(command) > maxCommand || strings.Contains(command, "\n") {
		return "", fmt.Errorf("ibsim: %q is not one command", command)
	}
	if _, err := io.WriteString(c.in, command+"\n"); err != nil {
		return "", fmt.Errorf("%w: %w", errAnswer, err)
	}
	return c.answer()
}

func (c console) answer() (string, error) {
	if err := c.out.SetReadDeadline(time.Now().Add(c.limit)); err != nil {
		return "", err
	}
	var said []byte
	for chunk := make([]byte, 4096); ; {
		n, err := c.out.Read(chunk)
		said = append(said, chunk[:n]...)
		if text, done := bytes.CutSuffix(said, []byte(prompt)); done {
			return string(text), nil
		}
		if err != nil {
			return "", fmt.Errorf("%w: %w", errAnswer, err)
		}
		if len(said) > maxAnswer {
			return "", fmt.Errorf("%w: it does not end", errAnswer)
		}
	}
}

// link puts a cable in or takes it out.
func (c console) link(p port, up bool) error {
	command := "Unlink " + p.String()
	if up {
		command = "ReLink " + p.String()
	}
	said, err := c.ask(command)
	if err != nil {
		return err
	}
	if said != "" {
		return fmt.Errorf("ibsim refused %s: %s", command, strings.TrimSpace(said))
	}
	return nil
}

var (
	aPort  = regexp.MustCompile(`(?m)^([0-9a-f]+)\t\[1\]\t.*\t lid (\d+) lmc .* (\w+)/(\w+)(?:\t#.*)?$`)
	states = map[string]string{"Down": "Down", "Init": "Initialize", "Armed": "Armed", "Active": "Active"}
)

// port asks for that of an adapter.
func (c console) port(n *node) (Port, error) {
	said, err := c.ask(fmt.Sprintf("Dump %q", n.id()))
	if err != nil {
		return Port{}, err
	}
	name := n.names[1]
	p := Port{End: fabric.End{Enclosure: strings.TrimSuffix(n.name, "/"+name), Port: name},
		GUID: n.portGUID(), System: partition.GUID(n.guid)}
	found := aPort.FindStringSubmatch(said)
	if found == nil || found[1] != strconv.FormatUint(uint64(p.GUID), 16) || states[found[3]] == "" {
		return Port{}, fmt.Errorf("ibsim tells of no port of %s: %q", n.id(), said)
	}
	lid, err := strconv.ParseUint(found[2], 10, 16)
	if err != nil {
		return Port{}, fmt.Errorf("ibsim tells of a LID that is none: %w", err)
	}
	p.LID, p.State, p.LinkUp = uint16(lid), states[found[3]], found[4] == "LinkUp"
	return p, nil
}

var aClient = regexp.MustCompile(`(?m)^Client (\d+): pid (\d+) `)

// clients gives the number of each client's place, and its process.
func (c console) clients() (map[string]int, error) {
	attached, err := c.ask("Attached")
	if err != nil {
		return nil, err
	}
	pids := map[string]int{}
	for _, found := range aClient.FindAllStringSubmatch(attached, -1) {
		if pids[found[1]], err = strconv.Atoi(found[2]); err != nil {
			return nil, fmt.Errorf("%w: %w", errAnswer, err)
		}
	}
	return pids, nil
}

// forget frees the places of the clients that are gone without a word. Else ibsim gives them what is meant for the next one at
// the same port, and has no room without end.
func (c console) forget(gone func(pid int) bool) error {
	pids, err := c.clients()
	if err != nil {
		return err
	}
	for place, pid := range pids {
		if gone(pid) {
			// ibsim may have found out by itself since, and then says that there is none.
			if _, err := c.ask("X " + place); err != nil {
				return err
			}
		}
	}
	return nil
}
