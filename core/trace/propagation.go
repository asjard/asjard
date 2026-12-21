package trace

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/metadata"
)

// MetadataCarrier implements propagation.TextMapCarrier for gRPC metadata.
// It allows the OpenTelemetry SDK to read/write trace headers from gRPC contexts.
type MetadataCarrier struct {
	md *metadata.MD
}

// TraceCarrier is implemented by protocol contexts
// (e.g. *rest.Context, *mcp.Context, *xamqp.Context)
// that can expose an OpenTelemetry text-map carrier for extract/inject.
type TraceCarrier interface {
	GetTraceCarrier() propagation.TextMapCarrier
}

// TextMapCarrier adapts any propagation.TextMapCarrier for NewTraceCarrier callers.
type TextMapCarrier struct {
	carrier propagation.TextMapCarrier
}

// HttpHeaderCarrier adapts net/http.Header as a propagation.TextMapCarrier.
// The underlying header map must be non-nil before Set is called.
type HttpHeaderCarrier http.Header

// AnyMapCarrier adapts map[string]any as a propagation.TextMapCarrier
// (e.g. AMQP message headers). The underlying map must be non-nil before Set.
type AnyMapCarrier map[string]any

// Ensure carriers strictly follow the OpenTelemetry interface at compile time.
var (
	_ propagation.TextMapCarrier = (*TextMapCarrier)(nil)
	_ propagation.TextMapCarrier = (*MetadataCarrier)(nil)
	_ propagation.TextMapCarrier = HttpHeaderCarrier(nil)
	_ propagation.TextMapCarrier = AnyMapCarrier(nil)
)

// NewTraceCarrier detects the context type and returns a carrier for trace propagation.
// Prefer TraceCarrier (REST/MCP/AMQP); otherwise use incoming gRPC metadata.
func NewTraceCarrier(ctx context.Context) propagation.TextMapCarrier {
	if carrier, ok := ctx.(TraceCarrier); ok {
		return &TextMapCarrier{carrier: carrier.GetTraceCarrier()}
	}

	md, ok := metadata.FromIncomingContext(ctx)
	if ok {
		return &MetadataCarrier{md: &md}
	}
	return &MetadataCarrier{md: &metadata.MD{}}
}

// --- MetadataCarrier (gRPC) ---

// Get retrieves a value from gRPC metadata for a given trace key (e.g. "traceparent").
func (c *MetadataCarrier) Get(key string) string {
	values := c.md.Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// Set injects a trace key-value pair into the gRPC metadata.
func (c *MetadataCarrier) Set(key string, value string) {
	c.md.Set(key, value)
}

// Keys returns all keys currently present in the gRPC metadata.
func (c *MetadataCarrier) Keys() []string {
	out := make([]string, 0, len(*c.md))
	for key := range *c.md {
		out = append(out, key)
	}
	return out
}

// --- TextMapCarrier ---

// Get delegates to the wrapped carrier.
func (c *TextMapCarrier) Get(key string) string {
	if c == nil || c.carrier == nil {
		return ""
	}
	return c.carrier.Get(key)
}

// Set delegates to the wrapped carrier.
func (c *TextMapCarrier) Set(key string, value string) {
	if c == nil || c.carrier == nil {
		return
	}
	c.carrier.Set(key, value)
}

// Keys delegates to the wrapped carrier.
func (c *TextMapCarrier) Keys() []string {
	if c == nil || c.carrier == nil {
		return nil
	}
	return c.carrier.Keys()
}

// --- HttpHeaderCarrier (HTTP headers) ---

// Get retrieves a header value (case-insensitive).
func (c HttpHeaderCarrier) Get(key string) string {
	return http.Header(c).Get(key)
}

// Set writes a header value. Panics if the underlying map is nil.
func (c HttpHeaderCarrier) Set(key, value string) {
	http.Header(c).Set(key, value)
}

// Keys returns the canonical header names present in the map.
func (c HttpHeaderCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

// --- AnyMapCarrier (AMQP-style headers) ---

// Get returns the string form of a header value. Lookup is case-insensitive.
func (c AnyMapCarrier) Get(key string) string {
	if c == nil {
		return ""
	}
	if v, ok := c[key]; ok {
		return anyToString(v)
	}
	for k, v := range c {
		if strings.EqualFold(k, key) {
			return anyToString(v)
		}
	}
	return ""
}

// Set stores a string header value using the provided key.
func (c AnyMapCarrier) Set(key, value string) {
	c[key] = value
}

// Keys returns all header names present in the map.
func (c AnyMapCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	return keys
}

func anyToString(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return fmt.Sprint(t)
	}
}
