package tracing

import (
	"fmt"
	"io"
	"strings"

	"github.com/yanang007/gobuildd/internal/conf"
)

// NodeTagAttr is the span attribute that carries GOBUILDD_NODE_TAG.
const NodeTagAttr = "gobuildd.node_tag"

// EnvConfig is the tracing environment shared by every process that writes
// spans: the trace commands, toolexec and prog. The package reads no
// environment: the commands' assembly code parses it into EnvConfig with
// the conf parser (ConfigFromEnviron does that and Config), and each field
// validates while it is parsed, so one invalid value rejects the whole
// config.
type EnvConfig struct {
	SessionDir string       `env:"GOBUILDD_TRACE_SESSION_DIR"`
	BaseDir    string       `env:"GOBUILDD_TRACE_BASE_DIR"`
	Key        string       `env:"GOBUILDD_TRACE_KEY"`
	Service    string       `env:"OTEL_SERVICE_NAME"`
	Attrs      attrs        `env:"GOBUILDD_TRACE_ATTRS"`
	NodeTag    conf.NodeTag `env:"GOBUILDD_NODE_TAG"`
	File       string       `env:"GOBUILDD_TRACE_FILE"`
	// Skip lists the skip keys of spans not to record, see Config.Skip.
	Skip conf.NameSet `env:"GOBUILDD_TRACE_SKIP"`
	// Batch and Concurrency bound export requests; unset or empty keeps
	// DefaultExportBatch and DefaultExportConcurrency.
	Batch       conf.Count  `env:"GOBUILDD_TRACE_EXPORT_BATCH"`
	Concurrency conf.Count  `env:"GOBUILDD_TRACE_EXPORT_CONCURRENCY"`
	URLTemplate string      `env:"GOBUILDD_TRACE_URL_TEMPLATE"`
	Rusage      conf.Toggle `env:"GOBUILDD_TRACE_RUSAGE"`
	OTLPEnv
}

// OTLPEnv is the standard OTLP exporter environment. Each traces-specific
// variable wins over its generic one, as HTTPExporterFromEnv reads them.
type OTLPEnv struct {
	TracesEndpoint    string `env:"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"`
	Endpoint          string `env:"OTEL_EXPORTER_OTLP_ENDPOINT"`
	TracesProtocol    string `env:"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL"`
	Protocol          string `env:"OTEL_EXPORTER_OTLP_PROTOCOL"`
	TracesHeaders     string `env:"OTEL_EXPORTER_OTLP_TRACES_HEADERS"`
	Headers           string `env:"OTEL_EXPORTER_OTLP_HEADERS"`
	TracesCompression string `env:"OTEL_EXPORTER_OTLP_TRACES_COMPRESSION"`
	Compression       string `env:"OTEL_EXPORTER_OTLP_COMPRESSION"`
	TracesTimeout     string `env:"OTEL_EXPORTER_OTLP_TRACES_TIMEOUT"`
	Timeout           string `env:"OTEL_EXPORTER_OTLP_TIMEOUT"`
}

// Exporter returns the OTLP/HTTP exporter o describes, nil when no
// endpoint is set. An invalid setting is an error naming the variable.
func (o OTLPEnv) Exporter() (*HTTPExporter, error) {
	values := map[string]string{
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT":    o.TracesEndpoint,
		"OTEL_EXPORTER_OTLP_ENDPOINT":           o.Endpoint,
		"OTEL_EXPORTER_OTLP_TRACES_PROTOCOL":    o.TracesProtocol,
		"OTEL_EXPORTER_OTLP_PROTOCOL":           o.Protocol,
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS":     o.TracesHeaders,
		"OTEL_EXPORTER_OTLP_HEADERS":            o.Headers,
		"OTEL_EXPORTER_OTLP_TRACES_COMPRESSION": o.TracesCompression,
		"OTEL_EXPORTER_OTLP_COMPRESSION":        o.Compression,
		"OTEL_EXPORTER_OTLP_TRACES_TIMEOUT":     o.TracesTimeout,
		"OTEL_EXPORTER_OTLP_TIMEOUT":            o.Timeout,
	}
	return HTTPExporterFromEnv(func(k string) string { return values[k] })
}

// Config returns the Config e describes, with warnings going to warn:
// attributes from GOBUILDD_TRACE_ATTRS plus gobuildd.node_tag from
// GOBUILDD_NODE_TAG, exporters from GOBUILDD_TRACE_FILE and the OTLP
// variables. An invalid OTLP setting is an error naming the variable, and
// the returned Config is then the zero Config.
func (e EnvConfig) Config(warn io.Writer) (Config, error) {
	c := Config{
		SessionDir:  e.SessionDir,
		BaseDir:     e.BaseDir,
		Key:         e.Key,
		Service:     e.Service,
		Attrs:       []Attr(e.Attrs),
		Warn:        warn,
		Rusage:      bool(e.Rusage),
		Batch:       int(e.Batch),
		Concurrency: int(e.Concurrency),
		URLTemplate: e.URLTemplate,
		skip:        e.Skip,
	}
	if e.NodeTag != "" {
		c.Attrs = MergeAttrs(c.Attrs, Attr{Key: NodeTagAttr, Value: String(string(e.NodeTag))})
	}
	if e.File != "" {
		c.Exporters = append(c.Exporters, FileExporter{Path: e.File})
	}
	h, err := e.OTLPEnv.Exporter()
	if err != nil {
		return Config{}, err
	}
	if h != nil {
		c.Exporters = append(c.Exporters, h)
	}
	return c, nil
}

// ConfigFromEnviron is the assembly of Config from environ (KEY=value
// pairs, as os.Environ): EnvConfig parsed by conf.ParseEnviron, then
// EnvConfig.Config. Any invalid value is an error naming the variable, and
// the returned Config is then the zero Config: a config is never half
// read. Only the commands' assembly code calls it.
func ConfigFromEnviron(environ []string, warn io.Writer) (Config, error) {
	var e EnvConfig
	if err := conf.ParseEnviron(&e, environ); err != nil {
		return Config{}, err
	}
	return e.Config(warn)
}

// ParseAttr parses one "key=value" attribute.
func ParseAttr(s string) (Attr, error) {
	k, v, ok := strings.Cut(s, "=")
	k = strings.TrimSpace(k)
	if !ok || k == "" {
		return Attr{}, fmt.Errorf("attribute %q: want key=value", s)
	}
	return Attr{Key: k, Value: String(v)}, nil
}

// attrs is GOBUILDD_TRACE_ATTRS: comma-separated key=value pairs.
type attrs []Attr

func (a *attrs) UnmarshalText(text []byte) error {
	var out []Attr
	for _, kv := range strings.Split(string(text), ",") {
		if strings.TrimSpace(kv) == "" {
			continue
		}
		attr, err := ParseAttr(kv)
		if err != nil {
			return err
		}
		out = MergeAttrs(out, attr)
	}
	*a = out
	return nil
}

// Skip reports whether spans with skip key key (such as "tool.compile" or
// "cache.get.hit") are dropped by GOBUILDD_TRACE_SKIP.
func (c Config) Skip(key string) bool {
	return c.skip[key]
}
