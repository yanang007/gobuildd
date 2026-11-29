package native

import (
	"cmp"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/yanang007/gobuildd/executor"
)

type execMetrics struct {
	actions    *prometheus.CounterVec
	inputBytes *prometheus.CounterVec
	duration   *prometheus.HistogramVec
}

func newExecMetrics(reg prometheus.Registerer, admission *admission) *execMetrics {
	admission.active = make(map[*waiter]struct{})
	reg.MustRegister(resourceCollector{admission})
	f := promauto.With(reg)
	return &execMetrics{
		actions: f.NewCounterVec(prometheus.CounterOpts{
			Name: "gobuildd_exec_actions_total", Help: "Execute responses by requested toolchain, target, node tag and result status.",
		}, []string{"tool", "go_version", "goos", "goarch", "result", "node_tag"}),
		inputBytes: f.NewCounterVec(prometheus.CounterOpts{
			Name: "gobuildd_exec_input_bytes_total", Help: "Input bytes successfully staged from the host Go cache or scratch CAS, or received via a blob upload.",
		}, []string{"source", "node_tag"}),
		duration: f.NewHistogramVec(prometheus.HistogramOpts{
			Name: "gobuildd_exec_duration_seconds", Help: "Time spent in each execution phase, including failed attempts.",
		}, []string{"tool", "go_version", "phase", "node_tag"}),
	}
}

// Capacity is shared by every node, so it has a single series with an empty
// tag. Queue and usage gauges are attributed to the nodes consuming them.
var (
	capacityDesc = prometheus.NewDesc("gobuildd_exec_resource_capacity", "Available capacity by resource dimension, shared across all node tags.", []string{"dimension", "node_tag"}, nil)
	inUseDesc    = prometheus.NewDesc("gobuildd_exec_resource_in_use", "Resource units allocated to admitted actions by dimension and node tag.", []string{"dimension", "node_tag"}, nil)
	queueDesc    = prometheus.NewDesc("gobuildd_exec_queue_length", "Actions currently waiting for admission by node tag.", []string{"node_tag"}, nil)
)

type resourceCollector struct{ a *admission }

func (c resourceCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- capacityDesc
	ch <- inUseDesc
	ch <- queueDesc
}

type nodeUsage struct {
	used   resources
	queued int
}

func (a *admission) usageByNode() map[string]*nodeUsage {
	a.mu.Lock()
	defer a.mu.Unlock()
	byTag := map[string]*nodeUsage{}
	node := func(tag string) *nodeUsage {
		if byTag[tag] == nil {
			byTag[tag] = &nodeUsage{used: resources{}}
		}
		return byTag[tag]
	}
	for w := range a.active {
		n := node(w.tag)
		for dim, units := range w.demand {
			n.used[dim] += units
		}
	}
	for entry := a.queue.Front(); entry != nil; entry = entry.Next() {
		node(entry.Value.(*waiter).tag).queued++
	}
	if len(byTag) == 0 {
		node("")
	}
	return byTag
}

func (c resourceCollector) Collect(ch chan<- prometheus.Metric) {
	byTag := c.a.usageByNode()
	for dim, capacity := range c.a.capacity {
		ch <- prometheus.MustNewConstMetric(capacityDesc, prometheus.GaugeValue, float64(capacity), dim, "")
		for tag, n := range byTag {
			ch <- prometheus.MustNewConstMetric(inUseDesc, prometheus.GaugeValue, float64(n.used[dim]), dim, tag)
		}
	}
	for tag, n := range byTag {
		ch <- prometheus.MustNewConstMetric(queueDesc, prometheus.GaugeValue, float64(n.queued), tag)
	}
}

// Each transition ends the previous phase. Ending with "" records the last
// phase even when staging fails or a queued request is canceled.
func (m *execMetrics) phases(a executor.Action, tag string) func(string) {
	if m == nil {
		return func(string) {}
	}
	tool, version := toolLabel(a), cmp.Or(executor.GoVersion(a.Platform[executor.Version]), "invalid")
	var current string
	var start time.Time
	return func(next string) {
		now := time.Now()
		if current != "" {
			m.duration.WithLabelValues(tool, version, current, tag).Observe(now.Sub(start).Seconds())
		}
		current, start = next, now
	}
}

func toolLabel(a executor.Action) string {
	if a.Platform[executor.Tool] == "compile" {
		return "compile"
	}
	return "invalid"
}

func (m *execMetrics) action(a executor.Action, tag, status string) {
	goos, arch := "invalid", "invalid"
	if _, err := a.Environment(); err == nil {
		goos, arch = a.Command.Environment["GOOS"], a.Command.Environment["GOARCH"]
	}
	version := cmp.Or(executor.GoVersion(a.Platform[executor.Version]), "invalid")
	m.actions.WithLabelValues(toolLabel(a), version, goos, arch, status, tag).Inc()
}
