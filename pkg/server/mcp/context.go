package mcp

import (
	"context"
	"maps"
	"net/http"
	"time"

	"github.com/asjard/asjard/v2/core/trace"
	"go.opentelemetry.io/otel/propagation"
)

// Context wraps the request context and HTTP headers so handlers/interceptors
// can type-assert ctx.(*mcp.Context) like rest.Context.
type Context struct {
	parent context.Context
	header http.Header
}

var _ trace.TraceCarrier = (*Context)(nil)

// NewContext returns a Context that implements context.Context and carries headers.
// header is cloned; a nil header becomes an empty non-nil map so SetHeader/trace inject are safe.
func NewContext(parent context.Context, header http.Header) *Context {
	if parent == nil {
		parent = context.Background()
	}
	c := &Context{parent: parent}
	if header != nil {
		c.header = header.Clone()
	} else {
		c.header = make(http.Header)
	}
	return c
}

// GetTraceCarrier exposes request headers for OpenTelemetry extract/inject.
func (c *Context) GetTraceCarrier() propagation.TextMapCarrier {
	return trace.HttpHeaderCarrier(c.header)
}

// Context returns the underlying parent context.
func (c *Context) Context() context.Context {
	if c == nil || c.parent == nil {
		return context.Background()
	}
	return c.parent
}

// WithContext replaces the underlying parent context.
func (c *Context) WithContext(ctx context.Context) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.parent = ctx
}

// Header returns the first value associated with the given key.
func (c *Context) Header(key string) string {
	if c == nil || c.header == nil {
		return ""
	}
	return c.header.Get(key)
}

// SetHeader sets the header entry associated with key to value.
func (c *Context) SetHeader(key, value string) {
	if c == nil {
		return
	}
	if c.header == nil {
		c.header = make(http.Header)
	}
	c.header.Set(key, value)
}

// Headers returns a copy of all request headers.
func (c *Context) Headers() map[string][]string {
	if c == nil || c.header == nil {
		return make(map[string][]string)
	}
	res := make(map[string][]string, len(c.header))
	maps.Copy(res, c.header)
	return res
}

// Deadline implements context.Context.
func (c *Context) Deadline() (time.Time, bool) {
	return c.Context().Deadline()
}

// Done implements context.Context.
func (c *Context) Done() <-chan struct{} {
	return c.Context().Done()
}

// Err implements context.Context.
func (c *Context) Err() error {
	return c.Context().Err()
}

// Value implements context.Context.
func (c *Context) Value(key any) any {
	return c.Context().Value(key)
}
