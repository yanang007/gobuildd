package cas

import (
	"context"
	"io"
)

// MetricsFunc reports bytes read from a named input source.
type MetricsFunc func(ctx context.Context, source string, bytes int64)

// MetricsWrapper reports one measurement when the caller closes an Input stream.
type MetricsWrapper struct {
	CAS
	metrics MetricsFunc
	source  string
}

// NewMetricsWrapper wraps next with input accounting. An empty source means
// "cas". A nil callback disables accounting.
func NewMetricsWrapper(next CAS, metrics MetricsFunc, source string) *MetricsWrapper {
	if source == "" {
		source = "cas"
	}
	return &MetricsWrapper{CAS: next, metrics: metrics, source: source}
}

func (w *MetricsWrapper) Open(ctx context.Context, d Digest, hint Hint) (io.ReadCloser, error) {
	r, err := w.CAS.Open(ctx, d, hint)
	if err != nil || hint != Input || w.metrics == nil {
		return r, err
	}
	return &inputReader{ReadCloser: r, report: func(n int64) { w.metrics(ctx, w.source, n) }}, nil
}

type inputReader struct {
	io.ReadCloser
	report func(int64)
	bytes  int64
}

func (r *inputReader) Read(buf []byte) (int, error) {
	n, err := r.ReadCloser.Read(buf)
	r.bytes += int64(n)
	return n, err
}

func (r *inputReader) Close() error {
	if r.report == nil {
		return nil
	}
	err := r.ReadCloser.Close()
	r.report(r.bytes)
	r.report = nil
	return err
}
