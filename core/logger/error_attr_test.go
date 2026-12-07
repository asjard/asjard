package logger

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type hiddenFieldsError struct {
	msg string
}

func (e hiddenFieldsError) Error() string { return e.msg }

func TestReplaceErrorAttrEncodesErrorAsString(t *testing.T) {
	var buf bytes.Buffer
	h := slog.NewJSONHandler(&buf, &slog.HandlerOptions{ReplaceAttr: replaceErrorAttr})
	slog.New(h).Error("response error", "err", hiddenFieldsError{msg: "rpc failed: unavailable"})

	out := buf.String()
	if !bytes.Contains(buf.Bytes(), []byte(`"err":"rpc failed: unavailable"`)) {
		t.Fatalf("error string missing: %s", out)
	}
}

func TestDesensitizeThenJSONEncodesGRPCError(t *testing.T) {
	var buf bytes.Buffer
	base := slog.NewJSONHandler(&buf, &slog.HandlerOptions{ReplaceAttr: replaceErrorAttr})
	// Non-nil desensitizer (has at least one key rule) used to turn errors into {}.
	UpdateDesensitizer(&DesensitizeConfig{
		Keys: []DesensitizeKey{{
			Name:              "password",
			ReplacementConfig: ReplacementConfig{Replacement: "***"},
		}},
	})
	t.Cleanup(func() { UpdateDesensitizer(&DesensitizeConfig{Disabled: true}) })

	h := NewDesensitizeHandler(base)
	err := status.Error(codes.Unavailable, "backend down")
	rec := slog.NewRecord(time.Now(), slog.LevelError, "response error", 0)
	rec.Add("err", err)
	if handleErr := h.Handle(t.Context(), rec); handleErr != nil {
		t.Fatal(handleErr)
	}

	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("json: %v body=%s", err, buf.String())
	}
	v, ok := got["err"].(string)
	if !ok {
		t.Fatalf("err still %T=%v body=%s", got["err"], got["err"], buf.String())
	}
	if v == "" || v == "{}" {
		t.Fatalf("empty err: %q body=%s", v, buf.String())
	}
}
