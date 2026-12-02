package execserver_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/internal/rules"
)

func admission(t *testing.T, capacity string) *execserver.Admission {
	t.Helper()
	c, err := execserver.ParseResources(capacity)
	if err != nil {
		t.Fatal(err)
	}
	return execserver.NewAdmission(c)
}

func res(t *testing.T, s string) execserver.Resources {
	t.Helper()
	r, err := execserver.ParseResources(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// demandRules decodes s as GOBUILDD_EXEC_DEMAND rules.
func demandRules(t *testing.T, s string) rules.Rules[execserver.Resources] {
	t.Helper()
	var rs rules.Rules[execserver.Resources]
	if err := rs.UnmarshalText([]byte(s)); err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestDemandCheckNamesTheRule(t *testing.T) {
	d := execserver.NewDemand(demandRules(t, `^a$=>cpu=1;^b$=>gpu=1`), res(t, "cpu=1"))
	if err := d.Check(res(t, "cpu=4")); err == nil || !strings.Contains(err.Error(), "demand rule ^b$") {
		t.Errorf("Check err = %v, want one naming demand rule ^b$", err)
	}
	if err := execserver.NewDemand(nil, res(t, "mem=1")).Check(res(t, "cpu=4")); err == nil || !strings.Contains(err.Error(), "default demand") {
		t.Errorf("Check err = %v, want one naming the default demand", err)
	}
}

// acquireAsync starts an Acquire and reports its result on the returned
// channel, so a test can tell whether it is still queued.
func acquireAsync(ctx context.Context, a *execserver.Admission, demand execserver.Resources) chan func() {
	ch := make(chan func(), 1)
	go func() {
		release, err := a.Acquire(ctx, demand)
		if err != nil {
			close(ch)
			return
		}
		ch <- release
	}()
	return ch
}

func waitQueued(t *testing.T, a *execserver.Admission, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for a.QueueLen() != n {
		if time.Now().After(deadline) {
			t.Fatalf("queue length %d, want %d", a.QueueLen(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func started(ch chan func()) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestAdmissionStartsInFIFOOrderAcrossDimensions(t *testing.T) {
	a := admission(t, "cpu=4,mem=8")
	ctx := context.Background()

	first, err := a.Acquire(ctx, res(t, "cpu=3,mem=2"))
	if err != nil {
		t.Fatal(err)
	}
	// big needs more cpu than is free; small would fit, but must wait
	// behind big.
	big := acquireAsync(ctx, a, res(t, "cpu=2,mem=2"))
	waitQueued(t, a, 1)
	small := acquireAsync(ctx, a, res(t, "cpu=1,mem=1"))
	waitQueued(t, a, 2)
	if started(big) || started(small) {
		t.Fatal("nothing may start while the head does not fit")
	}

	first()
	release := <-big
	waitQueued(t, a, 0)
	if r := <-small; r == nil {
		t.Fatal("small did not start")
	} else {
		r()
	}
	release()
	if got := a.InUse(); got["cpu"] != 0 || got["mem"] != 0 {
		t.Errorf("in use after release = %v", got)
	}
}

func TestAdmissionWaitsForEveryDimension(t *testing.T) {
	a := admission(t, "cpu=8,mem=4")
	ctx := context.Background()
	hold, _ := a.Acquire(ctx, res(t, "cpu=1,mem=4"))
	// Plenty of cpu, no mem: must wait.
	ch := acquireAsync(ctx, a, res(t, "cpu=1,mem=1"))
	waitQueued(t, a, 1)
	hold()
	(<-ch)()
}

func TestAdmissionRejectsDemandAboveCapacity(t *testing.T) {
	a := admission(t, "cpu=4,mem=8")
	_, err := a.Acquire(context.Background(), res(t, "cpu=2,mem=9"))
	if !errors.Is(err, execserver.ErrRejected) {
		t.Fatalf("err = %v, want ErrRejected", err)
	}
	if a.QueueLen() != 0 {
		t.Error("a rejected action must not queue")
	}
}

func TestAdmissionRejectsUnknownDimension(t *testing.T) {
	a := admission(t, "cpu=4")
	if _, err := a.Acquire(context.Background(), res(t, "gpu=1")); !errors.Is(err, execserver.ErrRejected) {
		t.Fatalf("err = %v, want ErrRejected", err)
	}
}

func TestAdmissionQueueTimeout(t *testing.T) {
	a := admission(t, "cpu=1")
	hold, _ := a.Acquire(context.Background(), res(t, "cpu=1"))
	defer hold()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := a.Acquire(ctx, res(t, "cpu=1"))
	if !errors.Is(err, execserver.ErrQueueTimeout) {
		t.Fatalf("err = %v, want ErrQueueTimeout", err)
	}
	if a.QueueLen() != 0 {
		t.Error("a timed-out action must leave the queue")
	}
}

func TestAdmissionReleaseOnCancelLetsTheNextStart(t *testing.T) {
	a := admission(t, "cpu=2")
	running, _ := a.Acquire(context.Background(), res(t, "cpu=2"))
	ctx, cancel := context.WithCancel(context.Background())
	canceled := acquireAsync(ctx, a, res(t, "cpu=2"))
	waitQueued(t, a, 1)
	next := acquireAsync(context.Background(), a, res(t, "cpu=1"))
	waitQueued(t, a, 2)

	cancel() // the head leaves; next still waits for cpu
	if _, ok := <-canceled; ok {
		t.Fatal("a canceled acquire must fail")
	}
	waitQueued(t, a, 1)
	running() // the canceled compile's slot is free again
	(<-next)()
	if got := a.InUse()["cpu"]; got != 0 {
		t.Errorf("cpu in use = %d, want 0", got)
	}
}

func TestParseResources(t *testing.T) {
	r, err := execserver.ParseResources(" cpu=32, mem=64 ")
	if err != nil || r["cpu"] != 32 || r["mem"] != 64 || len(r) != 2 {
		t.Fatalf("got %v, %v", r, err)
	}
	for _, bad := range []string{"cpu", "cpu=-1", "cpu=x", "=3", "cpu=1,cpu=2"} {
		if _, err := execserver.ParseResources(bad); err == nil {
			t.Errorf("ParseResources(%q) should fail", bad)
		}
	}
}

func TestDemandRulesFirstMatchWinsWithDefault(t *testing.T) {
	d := execserver.NewDemand(demandRules(t, `!^example\.com/local$=>cpu=99;^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2`), res(t, "cpu=1,mem=1"))
	for pkg, want := range map[string]string{
		"example.com/local": "cpu=1,mem=1",
		"example.com/big":   "cpu=8,mem=32",
		"example.com/small": "cpu=2",
		"other.org/x":       "cpu=1,mem=1",
	} {
		if got := d.For(pkg).String(); got != want {
			t.Errorf("For(%q) = %s, want %s", pkg, got, want)
		}
	}
}
