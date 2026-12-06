package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// TraceSkip is GOBUILDD_SERVER_TRACE_SKIP: the request groups that get no
// server span, as comma-separated keys. "cache" is every /cache/ request
// and "exec" every /exec/ request. "none" is the empty set, so every
// request is traced; it does not combine with keys. Surrounding spaces and
// empty entries are ignored.
type TraceSkip struct {
	cache, exec bool
}

// traceSkipVar names the variable in parse errors.
const traceSkipVar = "GOBUILDD_SERVER_TRACE_SKIP"

// UnmarshalText parses text as a TraceSkip. An unknown key, or none
// together with keys, is an error naming the variable.
func (s *TraceSkip) UnmarshalText(text []byte) error {
	var out TraceSkip
	var none, keys bool
	for _, entry := range strings.Split(string(text), ",") {
		switch k := strings.TrimSpace(entry); k {
		case "":
		case "none":
			none = true
		case "cache":
			out.cache, keys = true, true
		case "exec":
			out.exec, keys = true, true
		default:
			return fmt.Errorf("%s: unknown key %q, want cache, exec or none", traceSkipVar, k)
		}
	}
	if none && keys {
		return errors.New(traceSkipVar + ": none does not combine with cache or exec")
	}
	*s = out
	return nil
}

// Skip returns whether a request gets no server span: its path is under a
// skipped group's prefix.
func (s TraceSkip) Skip() func(*http.Request) bool {
	return func(r *http.Request) bool {
		p := r.URL.Path
		return s.cache && strings.HasPrefix(p, "/cache/") || s.exec && strings.HasPrefix(p, "/exec/")
	}
}
