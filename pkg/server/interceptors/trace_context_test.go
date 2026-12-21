package interceptors

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/asjard/asjard/v2/core/server"
	mtrace "github.com/asjard/asjard/v2/core/trace"
	"github.com/asjard/asjard/v2/pkg/server/rest"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

func TestTraceInterceptorDoesNotCycleProtocolContext(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	tp := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	otel.SetTracerProvider(tp)

	tr := &Trace{
		conf:       &mtrace.Config{Enabled: true},
		tracer:     otel.GetTracerProvider().Tracer("test"),
		propagator: otel.GetTextMapPropagator(),
	}
	interceptor := tr.Interceptor()
	info := &server.UnaryServerInfo{FullMethod: "/svc/Method", Protocol: "test"}

	t.Run("rest", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		rtx := rest.NewContext(req, httptest.NewRecorder())
		t.Cleanup(rtx.Close)

		_, err := interceptor(rtx, nil, info, func(ctx context.Context, _ any) (any, error) {
			_ = ctx.Value("probe")
			require.True(t, oteltrace.SpanContextFromContext(ctx).IsValid())
			return nil, nil
		})
		require.NoError(t, err)
	})

	t.Run("spanParentContext", func(t *testing.T) {
		parent := &fakeSpanParent{ctx: context.Background()}
		_, err := interceptor(parent, nil, info, func(ctx context.Context, _ any) (any, error) {
			_ = ctx.Value("probe")
			require.True(t, oteltrace.SpanContextFromContext(ctx).IsValid())
			require.True(t, oteltrace.SpanContextFromContext(parent.ctx).IsValid())
			return nil, nil
		})
		require.NoError(t, err)
	})
}

type fakeSpanParent struct {
	ctx context.Context
}

func (f *fakeSpanParent) Deadline() (time.Time, bool)       { return f.ctx.Deadline() }
func (f *fakeSpanParent) Done() <-chan struct{}              { return f.ctx.Done() }
func (f *fakeSpanParent) Err() error                         { return f.ctx.Err() }
func (f *fakeSpanParent) Value(key any) any                  { return f.ctx.Value(key) }
func (f *fakeSpanParent) Context() context.Context           { return f.ctx }
func (f *fakeSpanParent) WithContext(ctx context.Context)    { f.ctx = ctx }
