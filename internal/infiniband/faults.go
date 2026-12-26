// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"context"
	"maps"
	"slices"
	"syscall"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
)

// faults is what somebody made wrong with OpenSM.
type faults struct {
	crashed, hung bool
	lost          map[partition.PKey]bool
	all           []partition.Keyed // with those that are lost
	told          []fabric.Fault
}

// known is the partitions that OpenSM is to know. One that is there no more is not lost either.
func (f *faults) known(all []partition.Keyed) []partition.Keyed {
	f.all = all
	maps.DeleteFunc(f.lost, func(key partition.PKey, _ bool) bool { return !f.has(key) })
	return slices.DeleteFunc(slices.Clone(all), func(p partition.Keyed) bool { return f.lost[p.Key] })
}

func (f *faults) has(key partition.PKey) bool {
	return slices.ContainsFunc(f.all, func(p partition.Keyed) bool { return p.Key == key })
}

func (k *restarter) tell() {
	var now []fabric.Fault
	if k.crashed {
		now = append(now, fabric.Fault{Kind: fabric.ManagerCrash})
	}
	if k.hung {
		now = append(now, fabric.Fault{Kind: fabric.ManagerHang})
	}
	for _, key := range slices.Sorted(maps.Keys(k.lost)) {
		text, _ := key.MarshalText() //nolint:errcheck // it has none
		now = append(now, fabric.Fault{Kind: fabric.PartitionLost, Of: string(text)})
	}
	if k.Faulty != nil && !slices.Equal(k.told, now) {
		k.Faulty(now)
	}
	k.told = now
}

// Fail makes a ManagerCrash, a ManagerHang or a PartitionLost. The first two end with Mend and where the manager's enclosure
// loses its power, and the last with Mend and with the partition. It waits for Serve.
func (f *Fabric) Fail(ctx context.Context, fault fabric.Fault) error {
	switch fault.Kind {
	case fabric.ManagerCrash:
		return f.act(ctx, (*restarter).crash)
	case fabric.ManagerHang:
		return f.act(ctx, (*restarter).hang)
	case fabric.PartitionLost:
		var key partition.PKey
		if key.UnmarshalText([]byte(fault.Of)) != nil {
			return fabric.ErrNoPartition
		}
		return f.act(ctx, func(k *restarter) (refused, broken error) {
			if !k.has(key) {
				return fabric.ErrNoPartition, nil
			}
			if k.lost == nil {
				k.lost = map[partition.PKey]bool{}
			}
			k.lost[key] = true
			return nil, nil
		})
	}
	return fabric.ErrKind
}

// Mend undoes it. A manager that crashed is started, and one that hangs goes on.
func (f *Fabric) Mend(ctx context.Context, fault fabric.Fault) error {
	switch fault.Kind {
	case fabric.ManagerCrash:
		return f.act(ctx, func(k *restarter) (refused, broken error) { k.crashed = false; return nil, nil })
	case fabric.ManagerHang:
		return f.act(ctx, func(k *restarter) (refused, broken error) {
			if k.hung {
				k.hung = false
				k.sm.cmd.Process.Signal(syscall.SIGCONT) //nolint:errcheck // it may have ended
			}
			return nil, nil
		})
	case fabric.PartitionLost:
		return f.act(ctx, func(k *restarter) (refused, broken error) {
			var key partition.PKey
			if key.UnmarshalText([]byte(fault.Of)) == nil {
				delete(k.lost, key)
			}
			return nil, nil
		})
	}
	return fabric.ErrKind
}

// Settle waits until ibsim has each link, and OpenSM runs or not, as the source has it at the call, or later. OpenSM sets its
// routes after that, in a time of its own. It waits for Serve.
func (f *Fabric) Settle(ctx context.Context) error {
	// The first may be answered by a turn of Serve that had read the source before the call. The next turn has not.
	for range 2 {
		if err := f.act(ctx, func(*restarter) (refused, broken error) { return nil, nil }); err != nil {
			return err
		}
	}
	return nil
}

// act has Serve do it. What is refused is the caller's, and what is broken is Serve's end.
func (f *Fabric) act(ctx context.Context, do func(*restarter) (refused, broken error)) error {
	answer := make(chan error, 1)
	select {
	case f.asked <- func(k *restarter) error {
		refused, broken := do(k)
		if broken == nil {
			k.tell()
			answer <- refused
		}
		return broken
	}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-answer:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (k *restarter) crash() (refused, broken error) {
	if k.crashed {
		return nil, nil
	}
	if k.sm == nil && k.due == nil {
		return fabric.ErrNoManager, nil
	}
	if err := k.stop(); err != nil {
		return nil, err
	}
	k.crashed, k.hung = true, false
	k.missing.Store(true)
	return nil, nil
}

func (k *restarter) hang() (refused, broken error) {
	if k.hung {
		return nil, nil
	}
	if k.sm == nil {
		return fabric.ErrNoManager, nil
	}
	k.sm.cmd.Process.Signal(syscall.SIGSTOP) //nolint:errcheck // it may have ended
	k.hung = true
	return nil, nil
}
