// SPDX-License-Identifier: Apache-2.0

package site

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

// Between a hold and its release nothing moves, and a snapshot can be taken.
func TestAHold(t *testing.T) {
	try(t, func(l *lab) {
		acted := make(chan struct{}, 1)
		act := func(isOut bool) {
			go func() {
				if _, _, err := l.Do(time.Time{}, out("a/1", isOut)); err != nil {
					l.Error(err)
				}
				acted <- struct{}{}
			}()
			synctest.Wait()
		}
		done := func() bool {
			synctest.Wait()
			select {
			case <-acted:
				return true
			default:
				return false
			}
		}
		for range 2 { // a repeat of a hold is none
			if err := l.Hold(); err != nil {
				l.Fatal(err)
			}
		}
		act(true)
		if _, _, err := l.SnapshotBytes(); err != nil || done() {
			l.Error("no snapshot while it is held, or the act was done", err)
		}
		if _, err := l.Snapshot(filepath.Join(l.TempDir(), "s")); err != nil {
			l.Error(err)
		}
		l.Release()
		l.Release()
		if !done() {
			l.Error("an act waits after the release")
		}
		if err := l.Hold(); err != nil {
			l.Fatal(err)
		}
		act(false)
		time.Sleep(holdLimit - time.Nanosecond)
		if done() {
			l.Error("the hold ended early")
		}
		time.Sleep(time.Nanosecond)
		if !done() {
			l.Error("a hold does not end by itself")
		}
	})
}
