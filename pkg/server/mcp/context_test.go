package mcp

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestContextHeaderAssert(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	parent = context.WithValue(parent, "k", "v")

	ctx := NewContext(parent, http.Header{
		"Authorization": []string{"Bearer token"},
		"X-Request-Id":  []string{"rid-1"},
	})

	mtx, ok := any(ctx).(context.Context)
	require.True(t, ok)

	got, ok := mtx.(*Context)
	require.True(t, ok)
	require.Equal(t, "Bearer token", got.Header("Authorization"))
	require.Equal(t, "rid-1", got.Header("X-Request-Id"))
	require.Empty(t, got.Header("Missing"))
	require.Equal(t, "v", got.Value("k"))
	require.NotNil(t, got.Done())
	_, hasDeadline := got.Deadline()
	require.True(t, hasDeadline)
}

func TestContextNilHeader(t *testing.T) {
	ctx := NewContext(nil, nil)
	require.Empty(t, ctx.Header("Authorization"))
	require.Empty(t, ctx.Headers())
}

func TestContextWithContextAndSetHeader(t *testing.T) {
	ctx := NewContext(context.Background(), nil)
	ctx.SetHeader("Traceparent", "00-abc")
	require.Equal(t, "00-abc", ctx.Header("Traceparent"))

	child := context.WithValue(context.Background(), "span", "1")
	ctx.WithContext(child)
	require.Equal(t, "1", ctx.Value("span"))
	require.Equal(t, child, ctx.Context())
}
