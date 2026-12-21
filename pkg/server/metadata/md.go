package metadata

import (
	"context"

	"github.com/asjard/asjard/v2/pkg/server/mcp"
	"github.com/asjard/asjard/v2/pkg/server/rest"
	"github.com/spf13/cast"
	"google.golang.org/grpc/metadata"
)

// Val represents a metadata value.
// It is a string alias that provides convenient type conversion methods.
type Val string

// Get retrieves a metadata value from the context for a specific key.
// It automatically detects if the context is REST, MCP, or gRPC.
func Get(ctx context.Context, key string) Val {
	if rtx, ok := ctx.(*rest.Context); ok {
		if val := rtx.Header(key); len(val) > 0 {
			return Val(val)
		}
		return ""
	}
	if mtx, ok := ctx.(*mcp.Context); ok {
		if val := mtx.Header(key); len(val) > 0 {
			return Val(val)
		}
		return ""
	}

	md, ok := metadata.FromIncomingContext(ctx)
	if ok {
		if vals := md.Get(key); len(vals) > 0 {
			return Val(vals[0])
		}
	}

	return ""
}

// Int64 converts the metadata value to an int64 using robust casting.
func (v Val) Int64() int64 {
	return cast.ToInt64(v)
}

// Int32 converts the metadata value to an int32.
func (v Val) Int32() int32 {
	return cast.ToInt32(v)
}

// String returns the underlying string value.
func (v Val) String() string {
	return string(v)
}
