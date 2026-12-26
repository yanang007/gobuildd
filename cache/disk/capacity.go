package disk

import (
	"container/list"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Option configures a disk backend.
type Option func(*options)
type options struct{ limit int64 }

// WithCapacity sets a soft limit in bytes on unique output content.
// Use it only for a directory owned exclusively by this backend, never a
// shared GOCACHE. A nonpositive limit disables tracking, the default.
func WithCapacity(limit int64) Option { return func(o *options) { o.limit = limit } }

type capacity struct {
	dir   *gocache.Dir
	limit int64

	mu      sync.Mutex
	size    int64
	last    time.Time
	lru     list.List // cache.Digest, least recently used first
	outputs map[cache.OutputID]*list.Element
	writers map[cache.OutputID]int
}

func newCapacity(dir *gocache.Dir, limit int64) (*capacity, error) {
	entries, err := dir.Outputs()
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b gocache.Entry) int { return a.Time.Compare(b.Time) })
	c := &capacity{
		dir: dir, limit: limit,
		outputs: make(map[cache.OutputID]*list.Element, len(entries)),
		writers: make(map[cache.OutputID]int),
	}
	for _, e := range entries {
		c.add(cache.Digest{OutputID: cache.OutputID(e.OutputID), Size: e.Size})
		c.last = e.Time
	}
	c.evict()
	return c, nil
}

func (c *capacity) add(d cache.Digest) {
	c.outputs[d.OutputID] = c.lru.PushBack(d)
	c.size += d.Size
}

// Stamp every access in an exclusive cache. Go's hourly refresh would
// lose the order of a build's inputs across a restart.
func (c *capacity) stamp(id cache.OutputID) {
	now := time.Now()
	if now.Before(c.last.Add(time.Microsecond)) {
		now = c.last.Add(time.Microsecond)
	}
	c.last = now
	_ = os.Chtimes(c.dir.OutputFile(id[:]), now, now)
}

func (c *capacity) touch(id cache.OutputID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.outputs[id]; e != nil {
		c.lru.MoveToBack(e)
		c.stamp(id)
	}
}

// Pin an output between checking for an existing file and accounting for
// the result. Other writers may evict unrelated outputs during streaming.
func (c *capacity) begin(id cache.OutputID) {
	c.mu.Lock()
	c.writers[id]++
	c.mu.Unlock()
}

func (c *capacity) finish(d cache.Digest, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := d.OutputID
	c.writers[id]--
	if c.writers[id] == 0 {
		delete(c.writers, id)
	}

	if err == nil {
		if e := c.outputs[id]; e != nil {
			c.lru.MoveToBack(e)
		} else {
			c.add(d)
		}
		c.stamp(id)
	} else if c.outputs[id] == nil {
		// A PutAction can fail to publish the mapping after storing the output.
		if info, statErr := os.Stat(c.dir.OutputFile(id[:])); statErr == nil && info.Mode().IsRegular() {
			c.add(cache.Digest{OutputID: id, Size: info.Size()})
		}
	}
	c.evict()
}

func (c *capacity) evict() {
	// Keep the latest output available even when it alone exceeds the limit.
	for e := c.lru.Front(); e != c.lru.Back() && c.size > c.limit; {
		next := e.Next()
		victim := e.Value.(cache.Digest)
		if c.writers[victim.OutputID] > 0 {
			e = next
			continue
		}
		err := os.Remove(c.dir.OutputFile(victim.OutputID[:]))
		if err == nil || errors.Is(err, os.ErrNotExist) {
			c.size -= victim.Size
			delete(c.outputs, victim.OutputID)
			c.lru.Remove(e)
		}
		e = next
	}
}
