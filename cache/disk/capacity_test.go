package disk_test

import (
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/disk"
)

func capped(t *testing.T, dir string, limit int64) *disk.Backend {
	t.Helper()
	b, err := disk.New(dir, disk.WithCapacity(limit))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func content(s string) cache.Digest {
	return cache.Digest{OutputID: sha256.Sum256([]byte(s)), Size: int64(len(s))}
}

func open(s string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(s)), nil }
}

func write(t *testing.T, b cache.Backend, item cache.PutItem) {
	t.Helper()
	errs, err := b.Put(t.Context(), []cache.PutItem{item})
	if err != nil {
		t.Error(err)
		return
	}
	if errs[0] != nil {
		t.Error(errs[0])
	}
}

func check(t *testing.T, b cache.Backend, item cache.GetItem, want error) {
	t.Helper()
	results, err := b.Get(t.Context(), []cache.GetItem{item.MetadataOnly()})
	if err != nil {
		t.Fatal(err)
	}
	if got := results[0].Err; !errors.Is(got, want) {
		t.Fatalf("lookup %v: got %v, want %v", item, got, want)
	}
}

func TestCapacityCountsUniqueOutputsAndLeavesEvictedActionsAsMisses(t *testing.T) {
	b := capped(t, t.TempDir(), 6)
	abc, def := content("abc"), content("def")
	a1, a2 := cache.ActionID{1}, cache.ActionID{2}
	write(t, b, cache.PutAction(a1, abc, open("abc")))
	write(t, b, cache.PutOutput(def, open("def")))
	write(t, b, cache.BindAction(a2, abc))
	write(t, b, cache.PutOutput(abc, open("abc")))
	check(t, b, cache.ByAction(a1), nil)
	check(t, b, cache.ByAction(a2), nil)
	check(t, b, cache.ByOutput(def.OutputID), nil)
	write(t, b, cache.PutOutput(content("x"), open("x")))
	check(t, b, cache.ByAction(a1), cache.ErrMiss)
	check(t, b, cache.ByAction(a2), cache.ErrMiss)
	check(t, b, cache.ByOutput(abc.OutputID), cache.ErrMiss)
	check(t, b, cache.ByOutput(def.OutputID), nil)
}

func TestCapacityProtectsTheNewestOversizedOutput(t *testing.T) {
	b := capped(t, t.TempDir(), 2)
	x, big := content("x"), content("big")
	write(t, b, cache.PutOutput(x, open("x")))
	write(t, b, cache.PutOutput(big, open("big")))
	check(t, b, cache.ByOutput(x.OutputID), cache.ErrMiss)
	check(t, b, cache.ByOutput(big.OutputID), nil)
	write(t, b, cache.PutOutput(x, open("x")))
	check(t, b, cache.ByOutput(big.OutputID), cache.ErrMiss)
	check(t, b, cache.ByOutput(x.OutputID), nil)
}

func TestCapacityRecoversAccessOrderAndEnforcesReducedLimitOnRestart(t *testing.T) {
	b := capped(t, t.TempDir(), 6)
	a := cache.ActionID{1}
	write(t, b, cache.PutAction(a, content("abc"), open("abc")))
	write(t, b, cache.PutOutput(content("def"), open("def")))
	check(t, b, cache.ByAction(a), nil)
	b = capped(t, b.Dir(), 3)
	check(t, b, cache.ByAction(a), nil)
	check(t, b, cache.ByOutput(content("def").OutputID), cache.ErrMiss)
	write(t, b, cache.PutOutput(content("x"), open("x")))
	check(t, b, cache.ByAction(a), cache.ErrMiss)
}

// blockedClose keeps a duplicate write in flight while another output
// competes for its space.
type blockedClose struct {
	io.Reader
	reached, release chan struct{}
}

func (r *blockedClose) Close() error {
	close(r.reached)
	<-r.release
	return nil
}

func TestConcurrentReputAndEvictionKeepOneLiveOutput(t *testing.T) {
	b := capped(t, t.TempDir(), 1)
	a, z := content("a"), content("z")
	write(t, b, cache.PutOutput(a, open("a")))
	body := &blockedClose{strings.NewReader("a"), make(chan struct{}), make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		write(t, b, cache.PutOutput(a, func() (io.ReadCloser, error) { return body, nil }))
	}()
	select {
	case <-body.reached:
	case <-done:
		t.Fatal("write returned before closing its body")
	}
	added := make(chan struct{})
	go func() {
		defer close(added)
		write(t, b, cache.PutOutput(z, open("z")))
	}()
	select {
	case <-added:
	case <-time.After(5 * time.Second):
		t.Error("unrelated store blocked by a closing stream")
	}
	close(body.release)
	<-done
	<-added
	results, err := b.Get(t.Context(), []cache.GetItem{cache.ByOutput(a.OutputID).MetadataOnly(), cache.ByOutput(z.OutputID).MetadataOnly()})
	if err != nil {
		t.Fatal(err)
	}
	first, second := results[0].Err, results[1].Err
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, cache.ErrMiss) {
		t.Fatalf("want one hit and one miss, got %v, %v", first, second)
	}
}
