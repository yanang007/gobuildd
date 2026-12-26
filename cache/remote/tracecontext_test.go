package remote_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/trace"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/internal/server"
	"github.com/yanang007/gobuildd/internal/wire"
)

// TestRemoteSendsTheSpanContextOfItsContext checks the headers the cache
// server receives from a Remote over the client's trace context transport.
func TestRemoteSendsTheSpanContextOfItsContext(t *testing.T) {
	cache, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []http.Header
	h := server.New(chain.New(cache))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Clone())
		mu.Unlock()
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	r := remote.New(srv.URL, &http.Client{Transport: wire.TraceContextTransport(nil)})

	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{0x0a, 15: 0x01}, SpanID: trace.SpanID{0x0c, 7: 0x02}, TraceFlags: trace.FlagsSampled,
	})
	for _, c := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"traced", trace.ContextWithSpanContext(context.Background(), sc), "00-" + sc.TraceID().String() + "-" + sc.SpanID().String() + "-01"},
		{"untraced", context.Background(), ""},
	} {
		mu.Lock()
		got = nil
		mu.Unlock()
		if _, err := r.Get(c.ctx, []backend.GetItem{getAction("traced-get")}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		mu.Lock()
		headers := got
		mu.Unlock()
		if len(headers) == 0 {
			t.Fatalf("%s: the server got no request", c.name)
		}
		for _, hd := range headers {
			if v := hd.Get("traceparent"); v != c.want {
				t.Errorf("%s: traceparent = %q, want %q", c.name, v, c.want)
			}
			if c.want == "" {
				if _, ok := hd["Tracestate"]; ok {
					t.Errorf("%s: tracestate sent", c.name)
				}
			}
		}
	}
}
