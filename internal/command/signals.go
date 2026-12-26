// SPDX-License-Identifier: Apache-2.0

package command

import (
	"os/signal"
	"syscall"
)

// endAtOnce has a signal end this process as it ends any other. It is for a command that starts nothing and only works things
// out, which does not look at its context.
func endAtOnce() { signal.Reset(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP) }
