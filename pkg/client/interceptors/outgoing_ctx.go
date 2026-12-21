package interceptors

import (
	"context"
	"sync"

	"github.com/asjard/asjard/v2/core/client"
	"github.com/asjard/asjard/v2/core/config"
	"github.com/asjard/asjard/v2/core/constant"
	"github.com/asjard/asjard/v2/core/logger"
	"github.com/asjard/asjard/v2/core/trace"
	"github.com/asjard/asjard/v2/pkg/client/grpc"
	"github.com/asjard/asjard/v2/utils"
	"github.com/spf13/cast"
	"google.golang.org/grpc/metadata"
)

const (
	// OutgoingContextInterceptorName is the unique identifier for this bridging interceptor.
	OutgoingContextInterceptorName = "outgoingContext"
)

// OutgoingContext copies allowlisted values from a TraceCarrier context
// (REST/MCP HTTP headers) into outgoing gRPC metadata.
// Place it early in the client interceptor chain so downstream hops see the bridged metadata.
type OutgoingContext struct {
	cfg outgoingContextConfig
	cm  sync.RWMutex // Protects the configuration during dynamic updates.
}

// outgoingContextConfig defines which headers are allowed to pass through the bridge.
type outgoingContextConfig struct {
	allowAllHeaders bool
	// AllowHeaders contains user-defined headers to be forwarded.
	AllowHeaders utils.JSONStrings `json:"allowHeaders"`
	// BuiltInAllowHeaders contains framework-default headers (Tracing, Auth, etc.).
	BuiltInAllowHeaders utils.JSONStrings `json:"builtInAllowHeaders"`
}

var defaultOutgoingContextConfig = outgoingContextConfig{
	BuiltInAllowHeaders: utils.JSONStrings{
		"x-request-region",
		"x-request-az",
		"x-request-id",
		"x-request-instance",
		"Traceparent", // W3C Trace Context
		"X-Forwarded-For",
		"Authorization",
	},
}

// complete merges built-in defaults with user-provided configuration.
func (c outgoingContextConfig) complete() outgoingContextConfig {
	c.AllowHeaders = c.BuiltInAllowHeaders.Merge(c.AllowHeaders)
	return c
}

func init() {
	// Register the interceptor specifically for gRPC client protocols.
	client.AddInterceptor(OutgoingContextInterceptorName, NewOutgoingContext, grpc.Protocol)
}

// NewOutgoingContext initializes the interceptor and starts a configuration watcher.
func NewOutgoingContext() (client.ClientInterceptor, error) {
	interceptor := OutgoingContext{
		cfg: defaultOutgoingContextConfig,
	}
	if err := interceptor.load(config.WithWatch(interceptor.watch)); err != nil {
		logger.Error("get interceptor config fail", "interceptor", OutgoingContextInterceptorName, "err", err)
		return nil, err
	}
	return &interceptor, nil
}

// Name returns the interceptor's registration name.
func (*OutgoingContext) Name() string {
	return OutgoingContextInterceptorName
}

// Interceptor maps allowlisted HTTP headers from TraceCarrier contexts into outgoing gRPC metadata.
// Traceparent and Authorization are included by default so REST/MCP → gRPC keeps auth and the same trace.
func (o *OutgoingContext) Interceptor() client.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc client.ClientConnInterface, invoker client.UnaryInvoker) error {
		traceCarrier, ok := ctx.(trace.TraceCarrier)
		if !ok {
			// Non-HTTP sources (e.g. gRPC → gRPC) already carry metadata; skip bridging.
			return invoker(ctx, method, req, reply, cc)
		}

		md := make(metadata.MD)
		o.cm.RLock()
		allowHeaders := o.cfg.AllowHeaders
		o.cm.RUnlock()

		carrier := traceCarrier.GetTraceCarrier()
		for _, k := range allowHeaders {
			md[k] = []string{carrier.Get(k)}
			// Context values override headers when present (e.g. REST user values).
			if v := ctx.Value(k); v != nil {
				md[k] = []string{cast.ToString(v)}
			}
		}

		return invoker(metadata.NewOutgoingContext(outgoingParent(ctx), md),
			method, req, reply, cc)
	}
}

// outgoingParent prefers the protocol context's underlying parent (deadline/cancel/span)
// when available; otherwise keeps ctx so cancellation is not dropped.
func outgoingParent(ctx context.Context) context.Context {
	if outCtx, ok := ctx.(interface{ Context() context.Context }); ok {
		if parent := outCtx.Context(); parent != nil {
			return parent
		}
	}
	return ctx
}

func (o *OutgoingContext) load(opts ...config.Option) error {
	conf := defaultOutgoingContextConfig
	if err := config.GetWithUnmarshal(constant.ConfigInterceptorClientOutgoingContextPrefix, &conf, opts...); err != nil {
		return err
	}
	o.cm.Lock()
	o.cfg = conf.complete()
	o.cm.Unlock()
	return nil
}

// watch handles dynamic configuration updates (e.g., adding a new allowed header at runtime).
func (o *OutgoingContext) watch(event *config.Event) {
	if err := o.load(); err != nil {
		logger.Error("load outgoing context config fail", "err", err)
	}
}
