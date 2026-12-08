package xamqp

import (
	"context"
	"time"

	"github.com/asjard/asjard/v2/core/trace"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/metadata"
)

// Context wraps the request context and the RabbitMQ delivery so handlers
// can type-assert ctx.(*xamqp.Context) and read message headers/payload.
type Context struct {
	parent context.Context
	task   amqp.Delivery
}

var _ trace.TraceCarrier = (*Context)(nil)

// NewContext builds a consumer context from an AMQP delivery.
// Headers are ensured non-nil so trace inject/extract is safe.
func NewContext(parent context.Context, msg amqp.Delivery) *Context {
	if parent == nil {
		parent = context.Background()
	}
	if msg.Headers == nil {
		msg.Headers = amqp.Table{}
	}
	return &Context{parent: parent, task: msg}
}

// Context returns the underlying parent context.
func (c *Context) Context() context.Context {
	if c == nil || c.parent == nil {
		return context.Background()
	}
	return c.parent
}

// WithContext replaces the underlying parent context (e.g. attach span).
func (c *Context) WithContext(ctx context.Context) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.parent = ctx
}

// Body returns the raw byte payload of the AMQP message.
func (c *Context) Body() []byte {
	if c == nil {
		return nil
	}
	return c.task.Body
}

// Headers returns the AMQP message headers table.
func (c *Context) Headers() amqp.Table {
	if c == nil {
		return nil
	}
	return c.task.Headers
}

// Header returns a header value as string (case-insensitive key match).
func (c *Context) Header(key string) string {
	if c == nil {
		return ""
	}
	return trace.AnyMapCarrier(c.ensureHeaders()).Get(key)
}

// GetTraceCarrier exposes AMQP headers for OpenTelemetry extract/inject.
func (c *Context) GetTraceCarrier() propagation.TextMapCarrier {
	return trace.AnyMapCarrier(c.ensureHeaders())
}

// publishPropagateHeaders are keys copied from TraceCarrier into AMQP headers
// (aligned with outgoingContext built-in allowlist).
var publishPropagateHeaders = []string{
	"x-request-region",
	"x-request-az",
	"x-request-id",
	"x-request-instance",
	"traceparent",
	"tracestate",
	"baggage",
	"x-forwarded-for",
	"authorization",
}

// MergePublishHeaders builds AMQP publish headers by merging, in order:
//  1. metadata.FromIncomingContext (gRPC server → AMQP)
//  2. TraceCarrier allowlisted headers (REST/MCP → AMQP)
//  3. metadata.FromOutgoingContext (already-bridged client outgoing MD)
//  4. publish options headers (options win on key conflict)
//  5. OpenTelemetry inject from ctx so the current span's Traceparent is kept
//
// Returns a non-nil table suitable for amqp.Publishing.Headers.
func MergePublishHeaders(ctx context.Context, headers amqp.Table) amqp.Table {
	out := amqp.Table{}
	mergeMD(out, metadataFrom(ctx, metadata.FromIncomingContext))
	if tc, ok := ctx.(trace.TraceCarrier); ok {
		carrier := tc.GetTraceCarrier()
		for _, k := range publishPropagateHeaders {
			if v := carrier.Get(k); v != "" {
				out[k] = v
			}
		}
	}
	mergeMD(out, metadataFrom(ctx, metadata.FromOutgoingContext))
	for k, v := range headers {
		out[k] = v
	}
	// Current span on ctx must win over upstream Traceparent copied from MD.
	otel.GetTextMapPropagator().Inject(ctx, trace.AnyMapCarrier(out))
	return out
}

func metadataFrom(ctx context.Context, from func(context.Context) (metadata.MD, bool)) metadata.MD {
	md, ok := from(ctx)
	if !ok {
		return nil
	}
	return md
}

func mergeMD(dst amqp.Table, md metadata.MD) {
	for k, vals := range md {
		if len(vals) == 0 || vals[0] == "" {
			continue
		}
		dst[k] = vals[0]
	}
}

func (c *Context) ensureHeaders() amqp.Table {
	if c.task.Headers == nil {
		c.task.Headers = amqp.Table{}
	}
	return c.task.Headers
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
