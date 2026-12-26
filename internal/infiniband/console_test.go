// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/standin"
)

// talk is a console with something at its other end that answers each line, after what it says unasked.
func talk(t *testing.T, unasked string, answer func(line string) string) console {
	t.Helper()
	commands, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, answers, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		defer answers.Close()
		io.WriteString(answers, unasked)
		for lines := bufio.NewScanner(commands); lines.Scan(); {
			said := answer(lines.Text())
			end := max(0, len(said)-len(prompt))
			if _, err := io.WriteString(answers, said[:end]); err != nil {
				return
			}
			// Byte by byte, so that the prompt comes in parts. All of a long answer so would take longer than the limit.
			if _, err := io.Copy(answers, iotest.OneByteReader(strings.NewReader(said[end:]))); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() { in.Close(); out.Close(); standin.Wait(t, "the end of ibsim", over); commands.Close() })
	return console{in: in, out: out, limit: time.Minute}
}

// eager is ibsim's standard input. It notes a line that comes while there is still something to read, and answers each.
type eager struct {
	out, answers *os.File
	early        bool
}

func (e *eager) Write(b []byte) (int, error) {
	raw, err := e.out.SyscallConn()
	if err != nil {
		return 0, err
	}
	err = raw.Read(func(fd uintptr) bool {
		n, _ := syscall.Read(int(fd), make([]byte, 1))
		e.early = e.early || n > 0
		return true
	})
	if err != nil {
		return 0, err
	}
	_, err = io.WriteString(e.answers, prompt)
	return len(b), err
}

func TestReady(t *testing.T) {
	out, answers, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	defer answers.Close()
	io.WriteString(answers, "parsing: x\nNetwork simulator ready.\n"+prompt)
	in := &eager{out: out, answers: answers}
	if _, err := (console{in: in, out: out, limit: time.Minute}).ready(); err != nil || in.early {
		t.Errorf("%v; it asked before the first prompt: %t", err, in.early)
	}
}

func TestLink(t *testing.T) {
	var asked []string
	c := talk(t, "", func(line string) string {
		asked = append(asked, line)
		if len(asked) == 3 {
			return "# port 7 at nodeid \"S\" is not linked\n" + prompt
		}
		return prompt
	})
	p := port{&node{guid: 0x2a00, isSwitch: true}, 7}
	if err := errors.Join(c.link(p, false), c.link(p, true)); err != nil {
		t.Fatal(err)
	}
	if err := c.link(p, false); err == nil || !strings.Contains(err.Error(), "is not linked") {
		t.Error(err)
	}
	if want := `Unlink "S-0000000000002a00"[7],ReLink "S-0000000000002a00"[7]`; strings.Join(asked[:2], ",") != want {
		t.Error(asked)
	}
}

// dumped is what ibsim says of an adapter with one port.
func dumped(n *node, about string) string {
	return fmt.Sprintf("# Net status - Wed Dec 23 15:57:22 2026\n\n"+
		"Ca 1 %q\tnodeguid %x\tsysimgguid %x\n%x\t[1]\t%s\n#  dumped 1 nodes\n", n.id(), n.guid, n.guid, n.portGUID(), about)
}

func TestPort(t *testing.T) {
	n := &node{name: "a/b/hca0", guid: 0x0200000000002a00, names: map[int]string{1: "hca0"}}
	is := Port{End: fabric.End{Enclosure: "a/b", Port: "hca0"}, GUID: 0x0200000000002a01, System: 0x0200000000002a00}
	like := func(lid uint16, state string, linkUp bool) Port {
		p := is
		p.LID, p.State, p.LinkUp = lid, state, linkUp
		return p
	}
	const linked = "\"S-1\"[1]\t lid %s lmc 0 smlid 3  4x 100G %s"
	for _, c := range []struct {
		says string
		want Port // none for an error
	}{
		{dumped(n, fmt.Sprintf(linked, "12", "Active/LinkUp")), like(12, "Active", true)},
		{dumped(n, fmt.Sprintf(linked, "49151", "Armed/LinkUp\t# err_rate 3")), like(49151, "Armed", true)},
		{dumped(n, fmt.Sprintf(linked, "0", "Init/LinkUp")), like(0, "Initialize", true)},
		{dumped(n, "\t\t lid 7 lmc 0 smlid 3  4x 100G Down/Polling"), like(7, "Down", false)},
		{dumped(n, fmt.Sprintf(linked, "12", "?/LinkUp")), Port{}},
		{dumped(n, fmt.Sprintf(linked, "65536", "Active/LinkUp")), Port{}},
		{dumped(&node{guid: 0x2b00}, fmt.Sprintf(linked, "12", "Active/LinkUp")), Port{}},
		{"# nodeid \"H-0200000000002a00\" not found\n", Port{}},
	} {
		asked := ""
		got, err := talk(t, "", func(line string) string { asked = line; return c.says + prompt }).port(n)
		if got != c.want || (err == nil) != (c.want != Port{}) || asked != `Dump "H-0200000000002a00"` {
			t.Errorf("asked %q, and of\n%s\nit has %+v, %v", asked, c.says, got, err)
		}
	}
}

func TestForget(t *testing.T) {
	var asked []string
	c := talk(t, "", func(line string) string {
		asked = append(asked, line)
		if line == "Attached" {
			return "Client 0: pid 77 connected at \"H-1\" port 0x1, lid 1, qp 0 \n" +
				"Client 3: pid 7 connected at \"H-1\" port 0x1, lid 1, qp 0 SM\n" + prompt
		}
		return "disconnect client: bad clientid 3\n" + prompt
	})
	seven, none := func(pid int) bool { return pid == 7 }, func(int) bool { return false }
	if err := errors.Join(c.forget(seven), c.forget(none)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(asked, ","); got != "Attached,X 3,Attached" {
		t.Error(got)
	}
}

func TestNoAnswer(t *testing.T) {
	for _, c := range []struct {
		name, answer, says string
	}{
		{"none", "", "timeout"},
		{"no end", strings.Repeat("x", maxAnswer+1), "does not end"},
	} {
		t.Run(c.name, func(t *testing.T) {
			console := talk(t, "", func(string) string { return c.answer })
			if c.answer == "" {
				console.limit = time.Millisecond
			}
			if _, err := console.ask("Attached"); !errors.Is(err, errAnswer) || !strings.Contains(err.Error(), c.says) {
				t.Error(err)
			}
		})
	}
	console := talk(t, "", func(string) string { return prompt })
	for _, command := range []string{strings.Repeat("x", 127), "Dump\nDump"} {
		if _, err := console.ask(command); err == nil {
			t.Errorf("%q was asked", command)
		}
	}
	if _, err := console.ask(strings.Repeat("x", 126)); err != nil {
		t.Error(err)
	}
}

// However an answer comes, it is what is before the prompt.
func FuzzAnswer(f *testing.F) {
	f.Add("", 1)
	f.Add("# port 0 at nodeid \"H-1\" is not linked\n", 3)
	f.Add("sim>", 2)
	f.Add("ssim>  sim", 5)
	f.Fuzz(func(t *testing.T, text string, first int) {
		whole := text + prompt
		if strings.Index(whole, prompt) != len(text) || len(whole) > 4096 {
			t.Skip()
		}
		first = max(0, min(first, len(whole)))
		out, answers, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		go func() {
			defer answers.Close()
			io.WriteString(answers, whole[:first])
			io.WriteString(answers, whole[first:])
		}()
		if got, err := (console{out: out, limit: time.Minute}).answer(); err != nil || got != text {
			t.Errorf("%q, %v; want %q", got, err, text)
		}
	})
}
