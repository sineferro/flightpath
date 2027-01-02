// SPDX-License-Identifier: Apache-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/wholefile"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network"
)

// wrote is whatever flightpath and the programs that it runs write in the directory of a network, also what a kill leaves. It is
// of all kinds, as a network of the same name may have been of another. The .vm beside a socket is the host's.
var wrote = regexp.MustCompile(`^(?:` + strings.Join([]string{
	`(?:partitions\.conf|cards\.json|neighbours\.json)(?:\.new)?`,
	`partitions\.json|` + regexp.QuoteMeta(wholefile.Temp("partitions.json")),
	`sockets|sockets/[^/]+\.sw`,
	`console|console/[^/]+`,
	`devices(?:/[^/]+(?:/(?:disk\.qcow2|vars\.fd|base\.json|` + regexp.QuoteMeta(wholefile.Temp("base.json")) + `))?)?`,
	`ibsim\.(?:net|tables)|opensm\.conf|(?:ibsim|opensm)\.log(?:\.1)?`,
	`routes(?:\.new)?|routes\.\d+(?:/(?:(?:opensm|ibnetdiscover|saquery)\.txt|opensm-(?:lfts|sl2vl)\.dump))?`,
	`(?:run|saquery\d+)(?:/sys-\d+(?:/.+)?)?`, // the last is of ibsim's library
	`opensm|opensm/(?:(?:guid2lid|guid2mkey|neighbors|opensm-(?:sa|ftree-ca-order)\.dump)(?:\.tmp)?|opensm\.(?:mc)?fdbs|` +
		`opensm-(?:lfts|lid-matrix|sl2vl|torus|updn-roots)\.dump|opensm-subnet\.lst|opensm_port_counters\.log)`,
}, "|") + `)$`)

// left gives what earlier runs wrote in the directory of a network, and that directory, each after what is in it. A link is given
// itself, and never what it leads to.
func left(dir *os.Root, name string) (all []string, err error) {
	switch is, err := dir.Lstat(name); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case !is.IsDir():
		return nil, fmt.Errorf("--fresh erases nothing in %s, which is a link or a file: take it away yourself",
			filepath.Join(dir.Name(), name))
	}
	err = fs.WalkDir(dir.FS(), name, func(at string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case at == name || wrote.MatchString(strings.TrimPrefix(at, name+"/")):
			all = append(all, at)
		case e.IsDir():
			return fs.SkipDir
		}
		return nil
	})
	slices.Reverse(all)
	return all, err
}

// erase takes away what the last run left, and nothing of others. Whatever can be refused before a network starts is so first,
// and then nothing is erased: so the networks are made once in a directory of their own.
func (c serveConfig) erase(ctx context.Context, all []wired, cables *fabric.Cables) error {
	dir, err := os.OpenRoot(c.dir)
	if err != nil {
		return exitcode.Usage.Of(err)
	}
	defer dir.Close()
	kept := filepath.Base(c.kept())
	last := []string{kept, wholefile.Temp(kept)}
	for _, w := range all {
		names, err := left(dir, w.name)
		if err != nil {
			return exitcode.Usage.Of(err)
		}
		last = append(last, names...)
	}
	c.dir = filepath.Join(c.dir, ".fresh")
	if err := c.try(ctx, all, cables); err != nil {
		return err
	}
	for _, name := range last {
		// A directory stays where something else is in it.
		if e := dir.Remove(name); !errors.Is(e, fs.ErrNotExist) && !errors.Is(e, fs.ErrExist) {
			err = errors.Join(err, e)
		}
	}
	return exitcode.Usage.Of(err)
}

// try makes the networks, and starts none.
func (c *serveConfig) try(ctx context.Context, all []wired, cables *fabric.Cables) (err error) {
	if err := os.RemoveAll(c.dir); err != nil { // a kill may have left it
		return exitcode.Usage.Of(err)
	}
	members := []site.Member{}
	defer func() { err = errors.Join(err, closeAll(members), os.RemoveAll(c.dir)) }()
	for _, w := range all {
		m, err := c.member(ctx, w, network.Site{Source: w.source(cables), Log: slog.New(slog.DiscardHandler)})
		if err != nil {
			return err
		}
		members = append(members, m)
	}
	return nil
}
