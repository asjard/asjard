package xamqp

import (
	"context"
	"testing"

	"github.com/asjard/asjard/v2/core/trace"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"
)

func TestContextBodyAndHeaders(t *testing.T) {
	c := NewContext(context.Background(), amqp.Delivery{
		Body:    []byte("payload"),
		Headers: amqp.Table{"Traceparent": "00-abc"},
	})
	require.Equal(t, []byte("payload"), c.Body())
	require.Equal(t, "00-abc", c.Header("traceparent"))
	require.Implements(t, (*trace.TraceCarrier)(nil), c)
}

func TestContextGetTraceCarrier(t *testing.T) {
	c := NewContext(context.Background(), amqp.Delivery{
		Headers: amqp.Table{"traceparent": "00-amqp"},
	})
	carrier := trace.NewTraceCarrier(c)
	require.Equal(t, "00-amqp", carrier.Get("traceparent"))
	carrier.Set("baggage", "amqp-b")
	require.Equal(t, "amqp-b", c.Header("baggage"))
}

func TestMergePublishHeadersFromOutgoing(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(
		"authorization", "Bearer token",
		"traceparent", "00-outgoing",
	))
	headers := MergePublishHeaders(ctx, amqp.Table{
		"authorization": "from-options",
		"x-custom":      "1",
	})
	require.Equal(t, "from-options", headers["authorization"])
	require.Equal(t, "1", headers["x-custom"])
}

func TestMergePublishHeadersGRPCToAMQP(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	tp := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	otel.SetTracerProvider(tp)

	// Simulate gRPC server ctx: incoming metadata + current server span.
	incoming := metadata.NewIncomingContext(context.Background(), metadata.Pairs(
		"authorization", "Bearer from-grpc",
		"traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01",
	))
	ctx, span := tp.Tracer("test").Start(incoming, "grpc://svc/Method")
	defer span.End()

	headers := MergePublishHeaders(ctx, nil)
	require.Equal(t, "Bearer from-grpc", headers["authorization"])

	sc := oteltrace.SpanContextFromContext(otel.GetTextMapPropagator().Extract(
		context.Background(), trace.AnyMapCarrier(headers)))
	require.True(t, sc.IsValid())
	require.Equal(t, span.SpanContext().TraceID(), sc.TraceID())
	require.Equal(t, span.SpanContext().SpanID(), sc.SpanID())
}

func TestContextWithContext(t *testing.T) {
	c := NewContext(context.Background(), amqp.Delivery{})
	child := context.WithValue(context.Background(), "k", "v")
	c.WithContext(child)
	require.Equal(t, "v", c.Value("k"))
}
