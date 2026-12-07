package trace

import (
	"context"

	"github.com/asjard/asjard/v2/pkg/server/mcp"
	"github.com/asjard/asjard/v2/pkg/server/rest"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/metadata"
)

// MetadataCarrier implements propagation.TextMapCarrier for gRPC metadata.
// It allows the OpenTelemetry SDK to read/write trace headers from gRPC contexts.
type MetadataCarrier struct {
	md *metadata.MD
}

// HeaderCarrier implements propagation.TextMapCarrier for REST/HTTP requests.
// It wraps the custom rest.Context to access HTTP headers.
type HeaderCarrier struct {
	*rest.Context
}

// McpHeaderCarrier implements propagation.TextMapCarrier for MCP/HTTP requests.
type McpHeaderCarrier struct {
	*mcp.Context
}

// Ensure carriers strictly follow the OpenTelemetry interface at compile time.
var (
	_ propagation.TextMapCarrier = &HeaderCarrier{}
	_ propagation.TextMapCarrier = &McpHeaderCarrier{}
)

// NewTraceCarrier is a factory function that detects the context type (REST/MCP/gRPC)
// and returns the appropriate carrier for trace propagation.
func NewTraceCarrier(ctx context.Context) propagation.TextMapCarrier {
	switch c := ctx.(type) {
	case *rest.Context:
		return &HeaderCarrier{c}
	case *mcp.Context:
		return &McpHeaderCarrier{c}
	default:
		md, ok := metadata.FromIncomingContext(ctx)
		if ok {
			return &MetadataCarrier{md: &md}
		}
		return &MetadataCarrier{md: &metadata.MD{}}
	}
}

// --- MetadataCarrier Implementation (gRPC) ---

// Get retrieves a value from gRPC metadata for a given trace key (e.g., "traceparent").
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

// --- HeaderCarrier Implementation (REST/HTTP) ---

// Get retrieves a value from HTTP Request headers.
func (c *HeaderCarrier) Get(key string) string {
	value := c.Header(key)
	if len(value) == 0 {
		return ""
	}
	return value
}

// Set adds a trace header to the outgoing HTTP request.
func (c *HeaderCarrier) Set(key string, value string) {
	c.Request().Header.Set(key, value)
}

// Keys identifies all header keys present in the HTTP request.
func (c *HeaderCarrier) Keys() []string {
	headers := c.Headers()
	out := make([]string, 0, len(headers))
	for key := range headers {
		out = append(out, key)
	}
	return out
}

// --- McpHeaderCarrier Implementation (MCP/HTTP) ---

// Get retrieves a value from MCP request headers.
func (c *McpHeaderCarrier) Get(key string) string {
	value := c.Header(key)
	if len(value) == 0 {
		return ""
	}
	return value
}

// Set writes a trace header into the MCP context headers.
func (c *McpHeaderCarrier) Set(key string, value string) {
	c.SetHeader(key, value)
}

// Keys identifies all header keys present in the MCP request.
func (c *McpHeaderCarrier) Keys() []string {
	headers := c.Headers()
	out := make([]string, 0, len(headers))
	for key := range headers {
		out = append(out, key)
	}
	return out
}
