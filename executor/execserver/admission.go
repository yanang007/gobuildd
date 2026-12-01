package execserver

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yanang007/gobuildd/internal/rules"
)

// Resources is an amount of abstract, unitless resources by dimension, such
// as cpu=32,mem=64. The operator picks the dimensions and what a unit means
// (ADR 0010).
type Resources map[string]int64

// ParseResources parses "name=n,name=n". Each n is a non-negative integer and
// each name appears once.
func ParseResources(s string) (Resources, error) {
	r := Resources{}
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, num, ok := strings.Cut(part, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return nil, fmt.Errorf("resource %q: want name=n", part)
		}
		n, err := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("resource %q: want a whole number >= 0", part)
		}
		if _, dup := r[name]; dup {
			return nil, fmt.Errorf("resource %q given twice", name)
		}
		r[name] = n
	}
	return r, nil
}

// String formats r as "name=n,…" in name order.
func (r Resources) String() string {
	names := slices.Sorted(maps.Keys(r))
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n + "=" + strconv.FormatInt(r[n], 10)
	}
	return strings.Join(parts, ",")
}

// Errors from Admission.Acquire.
var (
	// ErrRejected reports a demand above the capacity of a dimension, or of
	// a dimension the server does not have. It can never start.
	ErrRejected = errors.New("demand exceeds capacity")
	// ErrQueueTimeout reports that the context ended while the action waited.
	ErrQueueTimeout = errors.New("queue timeout")
)

// Admission starts actions only when every dimension of their demand fits
// what is free; otherwise they wait in strict FIFO order, so a large action
// is never starved by smaller ones behind it.
type Admission struct {
	capacity Resources

	mu    sync.Mutex
	inUse Resources
	queue *list.List // of *waiter, head first
}

type waiter struct {
	demand Resources
	ready  chan struct{} // closed when the waiter holds its resources
}

// NewAdmission returns an Admission over capacity.
func NewAdmission(capacity Resources) *Admission {
	return &Admission{capacity: maps.Clone(capacity), inUse: Resources{}, queue: list.New()}
}

// Capacity returns a copy of the capacity.
func (a *Admission) Capacity() Resources { return maps.Clone(a.capacity) }

// InUse returns a copy of the resources held by running actions.
func (a *Admission) InUse() Resources {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := Resources{}
	for k := range a.capacity {
		out[k] = a.inUse[k]
	}
	return out
}

// QueueLen returns how many actions wait.
func (a *Admission) QueueLen() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.queue.Len()
}

// Acquire waits until demand fits and returns a function that releases it.
// It fails at once with ErrRejected for a demand that can never fit, and
// with ErrQueueTimeout when ctx ends first.
func (a *Admission) Acquire(ctx context.Context, demand Resources) (release func(), err error) {
	for k, n := range demand {
		if c, ok := a.capacity[k]; !ok || n > c {
			return nil, fmt.Errorf("%w: %s=%d, capacity %s", ErrRejected, k, n, a.capacity)
		}
	}
	w := &waiter{demand: demand, ready: make(chan struct{})}
	a.mu.Lock()
	e := a.queue.PushBack(w)
	a.startLocked()
	a.mu.Unlock()

	select {
	case <-w.ready:
		return a.releaser(demand), nil
	case <-ctx.Done():
		a.mu.Lock()
		defer a.mu.Unlock()
		select {
		case <-w.ready: // started just as ctx ended: give the resources back
			a.freeLocked(demand)
		default:
			a.queue.Remove(e)
			a.startLocked() // the head left; the next one may fit
		}
		return nil, fmt.Errorf("%w: %v", ErrQueueTimeout, ctx.Err())
	}
}

func (a *Admission) releaser(demand Resources) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.freeLocked(demand)
		})
	}
}

func (a *Admission) freeLocked(demand Resources) {
	for k, n := range demand {
		a.inUse[k] -= n
	}
	a.startLocked()
}

// startLocked starts waiters from the head while each one fits.
func (a *Admission) startLocked() {
	for e := a.queue.Front(); e != nil; e = a.queue.Front() {
		w := e.Value.(*waiter)
		for k, n := range w.demand {
			if a.inUse[k]+n > a.capacity[k] {
				return
			}
		}
		for k, n := range w.demand {
			a.inUse[k] += n
		}
		a.queue.Remove(e)
		close(w.ready)
	}
}

// Demand maps import paths to the resources their compile needs. Rules are
// tried in order and the first match wins (the shared rule language of
// GOBUILDD_SKIP_COMMANDS, ADR 0009); a "!" rule or no match gives the
// default.
type Demand struct {
	rules  rules.Rules
	values []Resources
	def    Resources
}

// ParseDemand parses "regex=>name=n,…;regex=>…". Each entry is split at its
// last "=>". A pattern cannot hold ";" or ",": write \x3b or \x2c.
func ParseDemand(s string, def Resources) (*Demand, error) {
	d := &Demand{def: def}
	var patterns []string
	for entry := range strings.SplitSeq(s, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		j := strings.LastIndex(entry, "=>")
		if j < 0 {
			return nil, fmt.Errorf("demand rule %q: want regex=>name=n,…", entry)
		}
		pat := strings.TrimSpace(entry[:j])
		if strings.Contains(pat, ",") {
			return nil, fmt.Errorf("demand rule %q: write a comma in the pattern as \\x2c", entry)
		}
		r, err := ParseResources(entry[j+len("=>"):])
		if err != nil {
			return nil, fmt.Errorf("demand rule %q: %w", entry, err)
		}
		patterns = append(patterns, pat)
		// Empty patterns are omitted from the parsed list and its demand values.
		if pat != "" {
			d.values = append(d.values, r)
		}
	}
	if err := d.rules.UnmarshalText([]byte(strings.Join(patterns, ","))); err != nil {
		return nil, err
	}
	if len(d.rules) == 0 {
		d.values = nil
	}
	return d, nil
}

// For returns the demand of the compile of importPath.
func (d *Demand) For(importPath string) Resources {
	if d == nil {
		return nil
	}
	if i, ok := d.rules.Match(importPath); ok && !d.rules[i].Neg {
		return d.values[i]
	}
	return d.def
}

// Check reports a demand that names a dimension capacity does not have.
// Demand above a capacity is allowed here; such a package is rejected per
// action, with fallback.
func (d *Demand) Check(capacity Resources) error {
	all := append([]Resources{d.def}, d.values...)
	for i, r := range all {
		for k := range r {
			if _, ok := capacity[k]; !ok {
				where := "the default demand"
				if i > 0 {
					where = "demand rule " + d.rules[i-1].Raw
				}
				return fmt.Errorf("%s names %q, which is not in the capacity %s", where, k, capacity)
			}
		}
	}
	return nil
}
