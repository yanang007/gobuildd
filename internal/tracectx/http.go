package tracectx

import (
	"net/http"

	"go.opentelemetry.io/otel/propagation"
)

// Do sends the request with its context's W3C trace headers when available.
func Do(client *http.Client, r *http.Request) (*http.Response, error) {
	propagator.Inject(r.Context(), propagation.HeaderCarrier(r.Header))
	return client.Do(r)
}

// ExtractHTTP makes the incoming W3C context available to request handlers.
func ExtractHTTP(r *http.Request) *http.Request {
	return r.WithContext(propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header)))
}
