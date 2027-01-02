// SPDX-License-Identifier: Apache-2.0

package device

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/libhootl/files/wholefile"
	"github.com/sineferro/libhootl/process/group"
	"github.com/sineferro/libhootl/qemu/child"
)

// The files of a device in its directory. Nothing else there is written or removed.
const (
	diskName = "disk.qcow2"
	baseName = "base.json"
	varsName = "vars.fd"

	imgTime  = 30 * time.Second // qemu-img writes a header, so more is a file system that hangs
	maxBase  = 8 << 10
	maxVars  = 16 << 20
	dirPerms = 0o700
)

// ErrImageChanged is that the disk of a device was made over another image than the one given now.
var ErrImageChanged = errors.New("the image is another than the disk was made over, so it would be damaged")

// base is what an overlay was made over. QEMU writes the overlay alone, which is nonsense over any other image.
type base struct {
	Image string    `json:"image"`
	Size  int64     `json:"size"`
	Time  time.Time `json:"time"`
}

// prepare makes the disk of m and the variables of its UEFI in dir, or keeps those that are there, and sets m.Disk and
// m.Vars. fresh removes them first. The image is only ever read.
func prepare(ctx context.Context, clk clock.Clock, t Tools, dir string, m *Machine, fresh bool) error {
	if err := os.MkdirAll(dir, dirPerms); err != nil {
		return err
	}
	disk, about, vars := filepath.Join(dir, diskName), filepath.Join(dir, baseName), filepath.Join(dir, varsName)
	image, err := os.Stat(m.File.Disk.Image)
	if err != nil {
		return err
	}
	for _, own := range []string{disk, about, vars} {
		if there, err := os.Stat(own); err == nil && os.SameFile(there, image) {
			return fmt.Errorf("%s is the image, which is never written to: give another directory", own)
		}
	}
	if fresh {
		for _, own := range []string{about, disk, vars} {
			if err := os.Remove(own); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	now := base{m.File.Disk.Image, image.Size(), image.ModTime().UTC()}
	was, err := readBase(about)
	_, missing := os.Stat(disk)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && errors.Is(missing, fs.ErrNotExist):
		// A disk without its note is of a run that ended while it made it.
		if err := overlay(ctx, clk, t.Img, disk, m.File.Disk); err != nil {
			return err
		}
		if err := wholefile.Replace(about, func(f *os.File) error { return json.NewEncoder(f).Encode(now) }); err != nil {
			return err
		}
	case err != nil:
		return err
	case missing != nil:
		return missing
	case was.Image != now.Image || was.Size != now.Size || !was.Time.Equal(now.Time):
		return ErrImageChanged
	}
	m.Disk = disk
	if m.File.Firmware != "uefi" {
		return nil
	}
	m.Code, m.Vars = t.Code, vars
	if _, err := os.Stat(vars); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	from, err := bounded.Open(t.Vars)
	if err != nil {
		return err
	}
	defer from.Close()
	return wholefile.New(vars, func(f *os.File) error {
		_, err := io.Copy(f, io.LimitReader(from, maxVars))
		return err
	})
}

func readBase(path string) (base, error) {
	f, err := bounded.Open(path)
	if err != nil {
		return base{}, err
	}
	defer f.Close()
	var b base
	if err := json.NewDecoder(io.LimitReader(f, maxBase)).Decode(&b); err != nil {
		return base{}, fmt.Errorf("%s is not what was written there: --fresh begins anew", path)
	}
	return b, nil
}

// overlay has qemu-img make a qcow2 file that reads from the image and takes all writes.
func overlay(ctx context.Context, clk clock.Clock, img, path string, d Disk) error {
	said := child.NewTail(child.MaxStderr)
	cmd := exec.Command(img, "create", "-q", "-f", "qcow2", "-F", d.Format, "-b", d.Image, path) //nolint:gosec // Find's qemu-img
	cmd.Stdout, cmd.Stderr = said, said
	g, err := group.Start(cmd, group.Killed)
	if err != nil {
		return fmt.Errorf("qemu-img: %w", err)
	}
	late := clk.NewTimer(imgTime)
	defer late.Stop()
	select {
	case <-g.Done():
		err = g.Wait()
	case <-late.C():
		err = errors.New("it did not end in time")
	case <-ctx.Done():
		err = ctx.Err()
	}
	g.Kill()
	<-g.Done()
	if err != nil {
		return fmt.Errorf("qemu-img did not make %s: %w: %s", path, err, strings.TrimSpace(string(said.Text())))
	}
	return nil
}
