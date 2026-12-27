// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package infiniband

import (
	"errors"
	"time"
)

type alarm struct{}

func newAlarm() (*alarm, error)          { return nil, errors.ErrUnsupported }
func (a *alarm) set(time.Duration) error { return errors.ErrUnsupported }
func (a *alarm) wait() error             { return errors.ErrUnsupported }
func (a *alarm) close()                  {}
