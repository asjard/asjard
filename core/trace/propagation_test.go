package trace

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/propagation"
	"google.golang.org/grpc/metadata"
)

func TestMetadataCarrier(t *testing.T) {
	md := metadata.Pairs("traceparent", "one", "traceparent", "two")
	carrier := &MetadataCarrier{md: &md}
	require.Equal(t, "one", carrier.Get("traceparent"))
	require.Empty(t, carrier.Get("missing"))
	carrier.Set("baggage", "value")
	require.Equal(t, "value", carrier.Get("baggage"))
	require.ElementsMatch(t, []string{"traceparent", "baggage"}, carrier.Keys())
}

func TestHttpHeaderCarrier(t *testing.T) {
	h := HttpHeaderCarrier(http.Header{
		"Traceparent": []string{"00-abc"},
	})
	require.Equal(t, "00-abc", h.Get("traceparent"))
	require.Empty(t, h.Get("missing"))
	h.Set("baggage", "b")
	require.Equal(t, "b", h.Get("baggage"))
	require.Contains(t, h.Keys(), "Traceparent")
	require.Contains(t, h.Keys(), "Baggage")
}

func TestAnyMapCarrier(t *testing.T) {
	h := AnyMapCarrier{"Traceparent": "00-map"}
	require.Equal(t, "00-map", h.Get("traceparent"))
	require.Empty(t, h.Get("missing"))
	h.Set("baggage", "c")
	require.Equal(t, "c", h.Get("baggage"))
	require.Contains(t, h.Keys(), "Traceparent")
	require.Contains(t, h.Keys(), "baggage")
}

type fakeTraceCarrier struct {
	h http.Header
}

func (f *fakeTraceCarrier) GetTraceCarrier() propagation.TextMapCarrier {
	return HttpHeaderCarrier(f.h)
}

func TestNewTraceCarrier(t *testing.T) {
	t.Run("grpc incoming metadata", func(t *testing.T) {
		grpcCtx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("traceparent", "grpc"))
		carrier := NewTraceCarrier(grpcCtx)
		require.IsType(t, &MetadataCarrier{}, carrier)
		require.Equal(t, "grpc", carrier.Get("traceparent"))
	})

	t.Run("empty context falls back to metadata carrier", func(t *testing.T) {
		carrier := NewTraceCarrier(context.Background())
		require.IsType(t, &MetadataCarrier{}, carrier)
		carrier.Set("traceparent", "new")
		require.Equal(t, "new", carrier.Get("traceparent"))
	})

	t.Run("TraceCarrier context", func(t *testing.T) {
		fc := &fakeTraceCarrier{h: http.Header{"Traceparent": []string{"http"}}}
		carrier := NewTraceCarrier(contextWithTraceCarrier{Context: context.Background(), TraceCarrier: fc})
		require.IsType(t, &TextMapCarrier{}, carrier)
		require.Equal(t, "http", carrier.Get("traceparent"))
		carrier.Set("baggage", "a")
		require.Equal(t, "a", carrier.Get("baggage"))
		require.Equal(t, "a", fc.h.Get("baggage"))
		require.Contains(t, carrier.Keys(), "Traceparent")
	})
}

func TestTextMapCarrierNilSafe(t *testing.T) {
	var carrier *TextMapCarrier
	require.Empty(t, carrier.Get("x"))
	require.Nil(t, carrier.Keys())
	carrier.Set("x", "y") // no panic

	carrier = &TextMapCarrier{}
	require.Empty(t, carrier.Get("x"))
	require.Nil(t, carrier.Keys())
	carrier.Set("x", "y") // no panic
}

// contextWithTraceCarrier embeds TraceCarrier into a context.Context for NewTraceCarrier tests.
type contextWithTraceCarrier struct {
	context.Context
	TraceCarrier
}
