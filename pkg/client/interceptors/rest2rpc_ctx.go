package interceptors

import (
	"context"
	"sync"

	"github.com/asjard/asjard/v2/core/client"
	"github.com/asjard/asjard/v2/core/config"
	"github.com/asjard/asjard/v2/core/constant"
	"github.com/asjard/asjard/v2/core/logger"
	"github.com/asjard/asjard/v2/pkg/client/grpc"
	"github.com/asjard/asjard/v2/pkg/server/mcp"
	"github.com/asjard/asjard/v2/pkg/server/rest"
	"github.com/asjard/asjard/v2/utils"
	"github.com/spf13/cast"
	"google.golang.org/grpc/metadata"
)

const (
	// Rest2RpcContextInterceptorName is the unique identifier for this bridging interceptor.
	Rest2RpcContextInterceptorName = "rest2RpcContext"
)

// Rest2RpcContext handles conversion of HTTP-based contexts (REST/MCP) into a gRPC-compatible context.
// This should typically be positioned at the very beginning of the interceptor chain.
type Rest2RpcContext struct {
	cfg rest2RpcContextConfig
	cm  sync.RWMutex // Protects the configuration during dynamic updates.
}

// httpHeaderContext is satisfied by rest.Context and mcp.Context.
type httpHeaderContext interface {
	Header(key string) string
	Context() context.Context
	Value(key any) any
}

// rest2RpcContextConfig defines which headers are allowed to pass through the bridge.
type rest2RpcContextConfig struct {
	allowAllHeaders bool
	// AllowHeaders contains user-defined headers to be forwarded.
	AllowHeaders utils.JSONStrings `json:"allowHeaders"`
	// BuiltInAllowHeaders contains framework-default headers (Tracing, Auth, etc.).
	BuiltInAllowHeaders utils.JSONStrings `json:"builtInAllowHeaders"`
}

var defaultRest2RpcContextConfig = rest2RpcContextConfig{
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
func (r rest2RpcContextConfig) complete() rest2RpcContextConfig {
	r.AllowHeaders = r.BuiltInAllowHeaders.Merge(r.AllowHeaders)
	return r
}

func init() {
	// Register the interceptor specifically for gRPC client protocols.
	client.AddInterceptor(Rest2RpcContextInterceptorName, NewRest2RpcContext, grpc.Protocol)
}

// NewRest2RpcContext initializes the interceptor and starts a configuration watcher.
func NewRest2RpcContext() (client.ClientInterceptor, error) {
	rest2RpcContext := Rest2RpcContext{
		cfg: defaultRest2RpcContextConfig,
	}
	// Fetch configuration from the provider and attach a reload listener.
	if err := config.GetWithUnmarshal(constant.ConfigInterceptorClientRest2RpcContextPrefix,
		&rest2RpcContext.cfg,
		config.WithWatch(rest2RpcContext.watch)); err != nil {
		logger.Error("get interceptor config fail", "interceptor", "rest2RpcContext", "err", err)
		return nil, err
	}
	rest2RpcContext.cfg = rest2RpcContext.cfg.complete()
	return &rest2RpcContext, nil
}

// Name returns the interceptor's registration name.
func (*Rest2RpcContext) Name() string {
	return Rest2RpcContextInterceptorName
}

// Interceptor provides the translation logic from HTTP headers to gRPC metadata.
func (r *Rest2RpcContext) Interceptor() client.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc client.ClientConnInterface, invoker client.UnaryInvoker) error {
		hctx, ok := asHTTPHeaderContext(ctx)
		if !ok {
			// Source is not REST/MCP (e.g., RPC to RPC); skip bridging.
			return invoker(ctx, method, req, reply, cc)
		}

		md := make(metadata.MD)
		r.cm.RLock()
		defer r.cm.RUnlock()

		for _, k := range r.cfg.AllowHeaders {
			md[k] = []string{hctx.Header(k)}
			if v := hctx.Value(k); v != nil {
				md[k] = []string{cast.ToString(v)}
			}
		}

		return invoker(metadata.NewOutgoingContext(hctx.Context(), md),
			method, req, reply, cc)
	}
}

func asHTTPHeaderContext(ctx context.Context) (httpHeaderContext, bool) {
	switch c := ctx.(type) {
	case *rest.Context:
		return c, true
	case *mcp.Context:
		return c, true
	default:
		return nil, false
	}
}

// watch handles dynamic configuration updates (e.g., adding a new allowed header at runtime).
func (r *Rest2RpcContext) watch(event *config.Event) {
	conf := defaultRest2RpcContextConfig
	if err := config.GetWithUnmarshal(constant.ConfigInterceptorClientRest2RpcContextPrefix, &conf); err == nil {
		r.cm.Lock()
		r.cfg = conf.complete()
		r.cm.Unlock()
	}
}
