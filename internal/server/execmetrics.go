package server

import (
	"context"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/internal/wire"
)

// execMetrics are the executor's RED metrics (ADR 0010). Per-request series
// carry the client's node tag; the resource and queue gauges describe the
// server as a whole.
type execMetrics struct {
	actions  *prometheus.CounterVec
	duration *prometheus.HistogramVec
	input    *prometheus.CounterVec
	gauges   []prometheus.Collector
}

var _ execserver.Observer = (*execMetrics)(nil)

func newExecMetrics(adm *execserver.Admission) *execMetrics {
	m := &execMetrics{
		actions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gobuildd_exec_actions_total",
			Help: "Executed actions by tool, Go version (\"invalid\" when the client's is malformed), target and result (ok or a failure status)." + nodeTagHelp,
		}, []string{"tool", "go_version", "goos", "goarch", "result", "node_tag"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gobuildd_exec_duration_seconds",
			Help:    "Time an action spent by phase: queue (waiting for resources), stage (copying inputs), run (compile)." + nodeTagHelp,
			Buckets: prometheus.ExponentialBuckets(0.005, 2, 16), // 5ms .. ~2.7min
		}, []string{"tool", "go_version", "phase", "node_tag"}),
		input: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "gobuildd_exec_input_bytes_total",
			Help: "Input bytes by source: gocache (the host GOCACHE), cas (the scratch CAS), upload (received from the client)." + nodeTagHelp,
		}, []string{"source", "node_tag"}),
	}
	if adm == nil {
		return m
	}
	for dim := range adm.Capacity() {
		labels := prometheus.Labels{"dimension": dim}
		m.gauges = append(m.gauges,
			prometheus.NewGaugeFunc(prometheus.GaugeOpts{
				Name: "gobuildd_exec_resource_in_use", Help: "Abstract resource units held by running actions.", ConstLabels: labels,
			}, func() float64 { return float64(adm.InUse()[dim]) }),
			prometheus.NewGaugeFunc(prometheus.GaugeOpts{
				Name: "gobuildd_exec_resource_capacity", Help: "Abstract resource units the executor has.", ConstLabels: labels,
			}, func() float64 { return float64(adm.Capacity()[dim]) }),
		)
	}
	m.gauges = append(m.gauges, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "gobuildd_exec_queue_length", Help: "Actions waiting for resources.",
	}, func() float64 { return float64(adm.QueueLen()) }))
	return m
}

func (m *execMetrics) collectors() []prometheus.Collector {
	return append([]prometheus.Collector{m.actions, m.duration, m.input}, m.gauges...)
}

func (m *execMetrics) Action(r *http.Request, ev execserver.ActionEvent) {
	tag := wire.NodeTagOf(r)
	m.actions.WithLabelValues(ev.Tool, ev.GoVersion, label(ev.GOOS), label(ev.GOARCH), ev.Result, tag).Inc()
	tm := ev.Timing
	for _, p := range []struct {
		name string
		done bool
		d    time.Duration
	}{{"queue", tm.Queued, tm.Queue}, {"stage", tm.Staged, tm.Stage}, {"run", tm.Ran, tm.Run}} {
		if p.done {
			m.duration.WithLabelValues(ev.Tool, ev.GoVersion, p.name, tag).Observe(p.d.Seconds())
		}
	}
}

type execTagKey struct{}

// The CAS sees the action context, not the HTTP request. Carry the
// validated node tag through to the input stream's close callback.
func withExecTag(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), execTagKey{}, wire.NodeTagOf(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (m *execMetrics) staged(ctx context.Context, source string, n int64) {
	tag, _ := ctx.Value(execTagKey{}).(string)
	m.recordBytes(tag, source, n)
}

func (m *execMetrics) InputBytes(r *http.Request, source string, n int64) {
	m.recordBytes(wire.NodeTagOf(r), source, n)
}

func (m *execMetrics) recordBytes(tag, source string, n int64) {
	if n > 0 {
		m.input.WithLabelValues(source, tag).Add(float64(n))
	}
}

// label keeps a client-supplied GOOS or GOARCH label short and plain.
func label(s string) string {
	if len(s) > 16 {
		return "invalid"
	}
	for _, c := range s {
		if !('a' <= c && c <= 'z' || '0' <= c && c <= '9') {
			return "invalid"
		}
	}
	return s
}
