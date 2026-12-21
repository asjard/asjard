package interceptors

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/asjard/asjard/v2/core/client"
	"github.com/asjard/asjard/v2/core/config"
	clientgrpc "github.com/asjard/asjard/v2/pkg/client/grpc"
	_ "github.com/asjard/asjard/v2/pkg/config/mem"
	"github.com/asjard/asjard/v2/pkg/server/mcp"
	"github.com/asjard/asjard/v2/pkg/server/rest"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

func TestMain(m *testing.M) {
	if err := config.Load(-1); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

type validatableRequest struct{ err error }

func (r validatableRequest) IsValid(string, string) error { return r.err }

type fakeConn struct{ protocol, service string }

func (c fakeConn) ServiceName() string                                              { return c.service }
func (c fakeConn) Protocol() string                                                 { return c.protocol }
func (c fakeConn) Conn() grpc.ClientConnInterface                                   { return c }
func (fakeConn) Invoke(context.Context, string, any, any, ...grpc.CallOption) error { return nil }
func (fakeConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, nil
}

func TestValidateInterceptor(t *testing.T) {
	wantErr := errors.New("invalid")
	called := false
	invoker := func(context.Context, string, any, any, client.ClientConnInterface) error {
		called = true
		return nil
	}
	validate := (&Validate{}).Interceptor()
	require.ErrorIs(t, validate(context.Background(), "/test", validatableRequest{err: wantErr}, nil, fakeConn{}, invoker), wantErr)
	require.False(t, called)
	require.NoError(t, validate(context.Background(), "/test", validatableRequest{}, nil, fakeConn{}, invoker))
	require.True(t, called)
}

func TestPanicInterceptor(t *testing.T) {
	panicInterceptor := (&Panic{}).Interceptor()
	err := panicInterceptor(context.Background(), "/test", "request", nil, fakeConn{protocol: "test", service: "service"},
		func(context.Context, string, any, any, client.ClientConnInterface) error { panic("boom") })
	require.Error(t, err)
	require.Equal(t, PanicInterceptorName, (&Panic{}).Name())
}

func TestCycleChainInterceptor(t *testing.T) {
	interceptor := (CycleChainInterceptor{}).Interceptor()
	called := false
	require.NoError(t, interceptor(context.Background(), "/svc/Method", nil, nil, fakeConn{}, func(context.Context, string, any, any, client.ClientConnInterface) error {
		called = true
		return nil
	}))
	require.True(t, called)

	cc := &clientgrpc.ClientConn{}
	ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(HeaderRequestChain, "grpc://svc.Method"))
	err := interceptor(ctx, "/svc/Method", nil, nil, cc, func(context.Context, string, any, any, client.ClientConnInterface) error {
		t.Fatal("cycle must stop invocation")
		return nil
	})
	require.Error(t, err)
}

func TestOutgoingContextPropagatesHTTPCancel(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/openapi/v1/payouts/create", nil)
	req.Header.Set("Authorization", "OPENAPI merchantA:token")
	parent, cancel := context.WithCancel(req.Context())
	req = req.WithContext(parent)
	rtx := rest.NewContext(req, httptest.NewRecorder())
	t.Cleanup(rtx.Close)

	interceptor := (&OutgoingContext{cfg: defaultOutgoingContextConfig.complete()}).Interceptor()
	cancel()
	err := interceptor(rtx, "/openapi.v1.trade.PayoutChannel/Create", nil, nil, fakeConn{protocol: "grpc", service: "svc"},
		func(ctx context.Context, _ string, _, _ any, _ client.ClientConnInterface) error {
			md, ok := metadata.FromOutgoingContext(ctx)
			require.True(t, ok)
			require.Equal(t, []string{"OPENAPI merchantA:token"}, md.Get("Authorization"))
			return ctx.Err()
		})
	require.ErrorIs(t, err, context.Canceled)
}

func TestOutgoingContextPropagatesMCPHeaders(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	mtx := mcp.NewContext(parent, http.Header{
		"Authorization": []string{"Bearer mcp-token"},
		"Traceparent":   []string{"00-trace"},
	})

	interceptor := (&OutgoingContext{cfg: defaultOutgoingContextConfig.complete()}).Interceptor()
	cancel()
	err := interceptor(mtx, "/example.api.v1.Hello/Say", nil, nil, fakeConn{protocol: "grpc", service: "svc"},
		func(ctx context.Context, _ string, _, _ any, _ client.ClientConnInterface) error {
			md, ok := metadata.FromOutgoingContext(ctx)
			require.True(t, ok)
			require.Equal(t, []string{"Bearer mcp-token"}, md.Get("Authorization"))
			require.Equal(t, []string{"00-trace"}, md.Get("Traceparent"))
			return ctx.Err()
		})
	require.ErrorIs(t, err, context.Canceled)
}

func TestOutgoingContextSkipsNonTraceCarrier(t *testing.T) {
	interceptor := (&OutgoingContext{cfg: defaultOutgoingContextConfig.complete()}).Interceptor()
	called := false
	err := interceptor(context.Background(), "/svc/Method", nil, nil, fakeConn{},
		func(ctx context.Context, _ string, _, _ any, _ client.ClientConnInterface) error {
			called = true
			_, ok := metadata.FromOutgoingContext(ctx)
			require.False(t, ok)
			return nil
		})
	require.NoError(t, err)
	require.True(t, called)
}

func TestOutgoingContextValueOverridesHeader(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Authorization", "from-header")
	rtx := rest.NewContext(req, httptest.NewRecorder())
	t.Cleanup(rtx.Close)
	rtx.SetUserValue("Authorization", "from-value")

	interceptor := (&OutgoingContext{cfg: defaultOutgoingContextConfig.complete()}).Interceptor()
	err := interceptor(rtx, "/svc/Method", nil, nil, fakeConn{},
		func(ctx context.Context, _ string, _, _ any, _ client.ClientConnInterface) error {
			md, ok := metadata.FromOutgoingContext(ctx)
			require.True(t, ok)
			require.Equal(t, []string{"from-value"}, md.Get("Authorization"))
			return nil
		})
	require.NoError(t, err)
}

func TestInterceptorNamesAndConstructors(t *testing.T) {
	constructors := []struct {
		name string
		fn   func() (client.ClientInterceptor, error)
	}{
		{PanicInterceptorName, NewPanic}, {ValidateInterceptorName, NewValidateInterceptor},
		{CycleChainInterceptorName, NewCycleChainInterceptor},
		{OutgoingContextInterceptorName, NewOutgoingContext},
	}
	for _, tc := range constructors {
		got, err := tc.fn()
		require.NoError(t, err)
		require.Equal(t, tc.name, got.Name())
		require.NotNil(t, got.Interceptor())
	}
}
