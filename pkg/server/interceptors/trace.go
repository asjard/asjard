package interceptors

import (
	"context"

	"github.com/asjard/asjard/v2/core/constant"
	"github.com/asjard/asjard/v2/core/logger"
	"github.com/asjard/asjard/v2/core/runtime"
	"github.com/asjard/asjard/v2/core/server"
	mtrace "github.com/asjard/asjard/v2/core/trace"
	"github.com/asjard/asjard/v2/pkg/server/rest"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
	"go.opentelemetry.io/otel/trace"
)

// spanParentContext is implemented by protocol contexts that keep a mutable parent
// (REST/MCP/AMQP) so the interceptor can attach a span without replacing the
// protocol-specific context value passed to handlers.
type spanParentContext interface {
	Context() context.Context
	WithContext(context.Context)
}

const (
	// TraceInterceptorName is the unique identifier for the tracing interceptor.
	TraceInterceptorName = "trace"
)

// Trace handles the lifecycle of distributed tracing spans for server-side requests.
type Trace struct {
	conf *mtrace.Config
	app  runtime.APP

	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
}

func init() {
	// Register the tracing interceptor globally for all protocols.
	server.AddInterceptor(TraceInterceptorName, NewTraceInterceptor)
}

// NewTraceInterceptor initializes the tracing component with the global OpenTelemetry provider.
func NewTraceInterceptor() (server.ServerInterceptor, error) {
	return &Trace{
		conf: mtrace.GetConfig(),
		app:  runtime.GetAPP(),
		// Create a tracer identified by the framework name and version.
		tracer: otel.GetTracerProvider().Tracer(constant.Framework,
			trace.WithInstrumentationVersion(constant.FrameworkVersion)),
		// Use the global propagator to handle carrier extraction/injection (e.g., W3C TraceContext).
		propagator: otel.GetTextMapPropagator(),
	}, nil
}

// Name returns the interceptor name.
func (*Trace) Name() string {
	return TraceInterceptorName
}

// Interceptor implements the tracing logic for every unary request.
func (t *Trace) Interceptor() server.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *server.UnaryServerInfo, handler server.UnaryHandler) (resp any, err error) {
		logger.L(ctx).Debug("start server interceptor", "interceptor", t.Name(), "full_method", info.FullMethod, "protocol", info.Protocol)
		// Skip if tracing is disabled in configuration.
		if !t.conf.Enabled {
			return handler(ctx, req)
		}

		// Prepare the carrier (headers/metadata) and extract existing trace context from the caller.
		carrier := mtrace.NewTraceCarrier(ctx)

		// Start a new Span.
		// Operation name format: {protocol}://{fullMethod} (e.g., grpc://api.User/Get).
		tx, span := t.tracer.Start(t.propagator.Extract(ctx, carrier),
			info.Protocol+"://"+info.FullMethod,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(semconv.ServiceName(t.app.Instance.Name), semconv.ServiceNamespace(t.app.Instance.Group)))
		defer span.End()

		// Inject the new span context back into the carrier for downstream propagation.
		t.propagator.Inject(tx, carrier)

		// Keep protocol-specific contexts so downstream code can still type-assert
		// (*rest.Context / *mcp.Context / *xamqp.Context) for headers.
		// Attach the span onto the underlying parent only — never WithContext(tx),
		// because tx's parent chain already contains the protocol context and would
		// recurse forever in Value().
		if rtx, ok := ctx.(*rest.Context); ok {
			rtx.WithContext(trace.ContextWithSpan(rtx.Context(), span))
			// Attach TraceID to REST user values so it can be sent back in HTTP headers.
			rtx.SetUserValue(rest.HeaderResponseRequestID, span.SpanContext().TraceID().String())
			rtx.SetUserValue(rest.HeaderResponseRequestMethod, info.FullMethod)
			return handler(rtx, req)
		}
		if parentCtx, ok := ctx.(spanParentContext); ok {
			parentCtx.WithContext(trace.ContextWithSpan(parentCtx.Context(), span))
			return handler(ctx, req)
		}
		// gRPC and other protocols: pass the span context from Start so Inject/downstream see it.
		return handler(tx, req)
	}
}
