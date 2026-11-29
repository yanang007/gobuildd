package native

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestAdmissionFIFO(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, err := newAdmission("cpu=2,mem=4", "cpu=1,mem=1", `[{"match":"^large","demand":"cpu=2,mem=4"},{"match":".*","demand":"cpu=1,mem=1"}]`)
		if err != nil {
			t.Fatal(err)
		}
		release, err := a.acquire(t.Context(), "small", "")
		if err != nil {
			t.Fatal(err)
		}
		first := make(chan func(), 1)
		second := make(chan func(), 1)
		enter := func(pkg string, got chan<- func()) {
			release, err := a.acquire(t.Context(), pkg, "")
			if err != nil {
				t.Error(err)
				return
			}
			got <- release
		}
		go enter("large", first)
		synctest.Wait()
		go enter("small", second)
		synctest.Wait()
		if s := a.snapshot(); s.Queued != 2 || s.InUse["mem"] != 1 {
			t.Fatal(s)
		}
		release()
		(<-first)()
		(<-second)()
		if s := a.snapshot(); s.Queued != 0 || s.InUse["mem"] != 0 || s.InUse["cpu"] != 0 {
			t.Fatal(s)
		}
	})
}

func TestAdmissionCancelAndTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, err := newAdmission("cpu=1", "cpu=1", `[{"match":"large","demand":"cpu=2"}]`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.acquire(t.Context(), "large", ""); !errors.Is(err, errDemandExceedsCapacity) {
			t.Fatal(err)
		}
		release, err := a.acquire(t.Context(), "small", "")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { _, err := a.acquire(ctx, "small", ""); done <- err }()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		ctx, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		if _, err := a.acquire(ctx, "small", ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		release()
		if s := a.snapshot(); s.Queued != 0 || s.InUse["cpu"] != 0 {
			t.Fatal(s)
		}
	})
}
