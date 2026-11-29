package native

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/yanang007/gobuildd/internal/rules"
)

type resources map[string]int64

var dimension = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
var errDemandExceedsCapacity = errors.New("demand exceeds executor capacity")

func parseResources(text string, capacity resources) (resources, error) {
	values := resources{}
	for entry := range strings.SplitSeq(text, ",") {
		key, raw, ok := strings.Cut(strings.TrimSpace(entry), "=")
		n, err := strconv.ParseInt(raw, 10, 64)
		_, duplicate := values[key]
		if !ok || !dimension.MatchString(key) || duplicate || err != nil || n < 0 {
			return nil, fmt.Errorf("invalid resource assignment %q", entry)
		}
		if capacity != nil {
			if _, ok := capacity[key]; !ok {
				return nil, fmt.Errorf("unknown resource %q", key)
			}
		}
		values[key] = n
	}
	return values, nil
}

type admission struct {
	capacity, defaultDemand resources
	matches                 rules.Set
	demands                 []resources
	mu                      sync.Mutex
	used                    resources
	queue                   list.List
	active                  map[*waiter]struct{} // enabled for the per-node usage collector
}

type waiter struct {
	ctx     context.Context
	tag     string
	demand  resources
	ready   chan struct{}
	granted bool
}

// Empty configuration gives each compile one slot. For custom dimensions the
// implicit default demand is one unit of every configured dimension.
func newAdmission(capacityText, defaultText, ruleText string) (*admission, error) {
	if capacityText == "" {
		capacityText = "cpu=" + strconv.Itoa(runtime.GOMAXPROCS(0))
	}
	capacity, err := parseResources(capacityText, nil)
	if err != nil {
		return nil, err
	}
	defaults := resources{}
	for key := range capacity {
		defaults[key] = 1
	}
	if defaultText != "" {
		defaults, err = parseResources(defaultText, capacity)
		if err != nil {
			return nil, err
		}
	}
	a := &admission{capacity: capacity, defaultDemand: defaults, used: resources{}}
	if ruleText == "" {
		return a, nil
	}
	var configs []struct {
		Match  string `json:"match"`
		Demand string `json:"demand"`
	}
	if err := json.Unmarshal([]byte(ruleText), &configs); err != nil {
		return nil, fmt.Errorf("demand rules: %w", err)
	}
	for _, cfg := range configs {
		set, err := rules.Parse(cfg.Match)
		if err != nil {
			return nil, err
		}
		if len(set) == 0 {
			return nil, fmt.Errorf("empty demand rule %q", cfg.Match)
		}
		demand, err := parseResources(cfg.Demand, capacity)
		if err != nil {
			return nil, err
		}
		for _, r := range set {
			a.matches = append(a.matches, r)
			a.demands = append(a.demands, demand)
		}
	}
	return a, nil
}

// ResourceSnapshot contains the configured capacity, allocated units and queue length.
type ResourceSnapshot struct {
	Capacity, InUse map[string]int64
	Queued          int
}

func (a *admission) snapshot() ResourceSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ResourceSnapshot{maps.Clone(a.capacity), maps.Clone(a.used), a.queue.Len()}
}

func (a *admission) acquire(ctx context.Context, pkg, tag string) (func(), error) {
	demand := a.defaultDemand
	if i := a.matches.FirstMatch(pkg); i >= 0 && !a.matches[i].Negative {
		demand = a.demands[i]
	}
	for key, n := range demand {
		if n > a.capacity[key] {
			return nil, fmt.Errorf("%w: %s needs %d, capacity %d", errDemandExceedsCapacity, key, n, a.capacity[key])
		}
	}
	w := &waiter{ctx: ctx, tag: tag, demand: demand, ready: make(chan struct{})}
	a.mu.Lock()
	entry := a.queue.PushBack(w)
	a.advance()
	a.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-w.ready:
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		a.queue.Remove(entry)
		if w.granted {
			a.release(w)
		} else {
			a.advance()
		}
		return nil, err
	}
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.release(w)
	}, nil
}

// release and advance run under mu. Grant the entire vector or leave the
// head in place; nobody can consume spare dimensions ahead of it.
func (a *admission) release(w *waiter) {
	delete(a.active, w)
	for key, n := range w.demand {
		a.used[key] -= n
	}
	a.advance()
}

func (a *admission) advance() {
	for entry := a.queue.Front(); entry != nil; entry = a.queue.Front() {
		w := entry.Value.(*waiter)
		if w.ctx.Err() == nil {
			for key, n := range w.demand {
				if n > a.capacity[key]-a.used[key] {
					return
				}
			}
			for key, n := range w.demand {
				a.used[key] += n
			}
			w.granted = true
			if a.active != nil {
				a.active[w] = struct{}{}
			}
		}
		a.queue.Remove(entry)
		close(w.ready)
	}
}
