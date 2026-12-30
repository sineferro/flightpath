// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/sineferro/libhootl/process/group"

	"github.com/sineferro/flightpath/internal/held"
)

const (
	maxLog  = 16 << 20
	maxLine = 64 << 10 // a longer one is in the file alone. OpenSM's have 4 KiB at most
	maxTail = 4 << 10  // of the log, where the reason for an end is looked for
	maxSaid = 512      // of a line, in an error
)

// program is one that runs until it is stopped, or ends by itself.
type program struct {
	cmd  *exec.Cmd
	all  *group.Group // with what it started
	log  *log
	done <-chan struct{} // closed when it has ended
}

// run starts a program that ends with this process. What it writes to stderr goes to its log. What it started itself ends after
// it, but not where this process is killed.
func run(cmd *exec.Cmd, l *log) (*program, error) {
	cmd.Stderr = l
	all, err := group.Start(cmd, group.Killed)
	if err != nil {
		return nil, err
	}
	return &program{cmd, all, l, all.Done()}, nil
}

// environ is this process's own, without what would lead ibsim's library to another ibsim.
func environ() []string {
	return slices.DeleteFunc(os.Environ(), func(v string) bool {
		return strings.HasPrefix(v, "IBSIM_") || strings.HasPrefix(v, "SIM_")
	})
}

// stop ends what the program started too. Where it is a script, the one that matters is its child.
func (p *program) stop() {
	p.all.Kill()
	<-p.done
}

// ended is the error of a program that was not to end.
func (p *program) ended() error {
	return fmt.Errorf("%s ended by itself, %v: see %s, which says %q", filepath.Base(p.cmd.Path), p.cmd.ProcessState,
		p.log.file.Name(), p.log.reason())
}

// log is a file that begins again when it is full, and looks out for a word.
type log struct {
	group *held.Group // whose programs write to it
	file  *os.File
	max   int64

	mu   sync.Mutex
	size int64
	from int64 // where the present program's begins
	word []byte
	tail []byte
	seen chan struct{}     // closed once the word was written
	part []byte            // of a line
	long bool              // the line is too long, and is passed over
	each func(line []byte) // has every line, nil for none
}

// newLog keeps the one that is there as path.1, which says why the last run ended.
func newLog(path string, group *held.Group) (*log, error) {
	if err := os.Rename(path, path+".1"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	return &log{group: group, file: f, max: maxLog}, err
}

// await is for a program that is started now. It gives a channel that is closed when the word is written.
func (l *log) await(word string) <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.word, l.tail, l.seen, l.from = []byte(word), nil, make(chan struct{}), l.size
	return l.seen
}

// reason is what the program said last of an error, and else its last line that is not empty. OpenSM goes on for some lines
// after an error that ends it, and marks each error.
func (l *log) reason() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := make([]byte, min(l.size-l.from, maxTail))
	n, _ := l.file.ReadAt(b, l.size-int64(len(b)))
	lines := bytes.Split(bytes.TrimSpace(b[:n]), []byte("\n"))
	last := lines[len(lines)-1]
	for _, line := range lines {
		if bytes.Contains(line, []byte(" ERR ")) {
			last = line
		}
	}
	return string(last[:min(len(last), maxSaid)])
}

// Write never fails, as that would end a program for want of a disk. The goroutine is one of os/exec's.
func (l *log) Write(b []byte) (int, error) {
	l.group.Do(func() { l.write(b) })
	return len(b), nil
}

func (l *log) write(b []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size+int64(len(b)) > l.max && l.file.Truncate(0) == nil {
		l.size, l.from = 0, 0
	}
	n, _ := l.file.WriteAt(b, l.size)
	l.size += int64(n)
	if l.each != nil {
		for rest, whole := b, true; whole; {
			var part []byte
			part, rest, whole = bytes.Cut(rest, []byte("\n"))
			l.long = l.long || len(l.part)+len(part) > maxLine
			if !l.long {
				l.part = append(l.part, part...)
			}
			if !whole {
				break
			}
			if !l.long {
				l.each(l.part)
			}
			l.part, l.long = l.part[:0], false
		}
	}
	if l.word != nil {
		l.tail = append(l.tail, b...)
		if bytes.Contains(l.tail, l.word) {
			close(l.seen)
			l.word = nil
		}
		l.tail = bytes.Clone(l.tail[max(0, len(l.tail)-len(l.word)):])
	}
}
