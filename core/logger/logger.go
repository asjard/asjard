package logger

import (
	"context"
	"log/slog"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/asjard/asjard/v2/core/constant"
	"go.opentelemetry.io/otel/trace"
	"gopkg.in/natefinch/lumberjack.v2"
)

// Logger is the main structure for logging operations.
// It supports context-aware logging and caller information tracking.
type Logger struct {
	ctx        context.Context
	callerSkip int          // Number of external wrapper stack frames to skip
	sourcePC   uintptr      // Explicit source program counter for wrappers that resolve callers themselves
	slogger    *slog.Logger // The underlying structured logger
}

// Config defines the parameters for log file management and formatting.
type Config struct {
	FileName    string            `json:"filepath"`    // Path to the log file
	MaxSize     int               `json:"maxSize"`     // Maximum size in megabytes before rotation
	MaxAge      int               `json:"maxAge"`      // Maximum days to retain old log files
	MaxBackups  int               `json:"maxBackups"`  // Maximum number of old log files to keep
	Compress    bool              `json:"compress"`    // Whether to compress rotated files
	Level       string            `json:"level"`       // Logging threshold (DEBUG, INFO, etc.)
	Format      string            `json:"format"`      // Output format (Text or Json)
	Desensitize DesensitizeConfig `json:"desensitize"` // Global field desensitization rules
}

// NewLoggerHandler is a factory type for creating custom slog handlers.
type NewLoggerHandler func() slog.Handler

// DefaultConfig provides sensible defaults (stdout, JSON format, INFO level).
var DefaultConfig = Config{
	FileName:   "/dev/stdout",
	MaxSize:    100,
	MaxAge:     0,
	MaxBackups: 10,
	Compress:   true,
	Level:      INFO.String(),
	Format:     Json.String(),
	// Desensitize defaults to on (Disabled == false).
	Desensitize: DesensitizeConfig{
		ReplacementConfig: ReplacementConfig{
			Replacement: "***",
			KeepPrefix:  3,
			KeepSuffix:  4,
		},
		MaxDepth: 8,
		BuiltinKeys: []DesensitizeKey{
			{Name: "password", ReplacementConfig: ReplacementConfig{KeepPrefix: -1, KeepSuffix: -1}},
			{Name: "pwd", ReplacementConfig: ReplacementConfig{KeepPrefix: -1, KeepSuffix: -1}},
			{Name: "pwd_md5", ReplacementConfig: ReplacementConfig{KeepPrefix: -1, KeepSuffix: -1}},
			{Name: "secret"},
			{Name: "token"},
			{Name: "access_token"},
			{Name: "refresh_token"},
			{Name: "authorization"},
			{Name: "cookie"},
			{Name: "set-cookie"},
			{Name: "api_key"},
			{Name: "apikey"},
			{Name: "private_key"},
			{Name: "privateKey"},
			{Name: "publicKey"},
			{Name: "publicKey"},
			{Name: "mobile"},
			{Name: "phone"},
			{Name: "email"},
			{Name: "id_card"},
			{Name: "idcard"},
			{Name: "bank_card"},
			{Name: "bankcard"},
			{Name: "credit_card"},
			{Name: "account_no"},
			{Name: "accessKey"},
			{Name: "access_key"},
			{Name: "secretKey"},
			{Name: "secret_key"},
			{Name: "address"},
			{Name: "postal_code"},
			{Name: "postalCode"},
			{Name: "aesKey"},
			{Name: "aes_key"},
			{Name: "aesIv"},
			{Name: "aes_iv"},
		},
	},
}

var (
	// defaultLogger is stored atomically to allow safe runtime updates to the logging configuration.
	defaultLogger atomic.Pointer[Logger]
	loggerPrefix  = funcPrefix(packageMarker)
)

const (
	maxCallerDepth   = 16
	runtimeCallDepth = 2
)

func packageMarker() {}

func init() {
	// Initialize the default logger on package load.
	defaultLogger.Store(DefaultLogger(slog.New(NewSlogHandler(&DefaultConfig))))
}

// L returns a logger instance bound to the provided context.
// This is the primary entry point for context-aware logging.
//
//go:noinline
func L(ctx context.Context) *Logger {
	return defaultLogger.Load().withContext(ctx)
}

// DefaultLogger creates a basic Logger wrapper around a slog instance.
//
//go:noinline
func DefaultLogger(slogger *slog.Logger) *Logger {
	return &Logger{
		ctx:        context.TODO(),
		callerSkip: 0,
		sourcePC:   0,
		slogger:    slogger,
	}
}

// SetLoggerHandler allows users to override the global logger with a custom handler.
func SetLoggerHandler(newFunc NewLoggerHandler) {
	defaultLogger.Store(DefaultLogger(slog.New(newFunc())))
}

// replaceErrorAttr encodes error values as their Error() string.
// slog's JSON handler otherwise reflects the concrete type; gRPC/status errors
// and other types with unexported fields become empty objects like {"err":{}}.
func replaceErrorAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() != slog.KindAny {
		return a
	}
	if err, ok := a.Value.Any().(error); ok {
		return slog.String(a.Key, err.Error())
	}
	return a
}

// NewSlogHandler initializes a slog handler with rotation support via lumberjack.
// When desensitization is enabled, the base handler is wrapped so all attributes
// (including accessLog / gorm adapters that call NewSlogHandler) are masked.
func NewSlogHandler(cfg *Config) slog.Handler {
	writer := &lumberjack.Logger{
		Filename:   cfg.FileName,
		MaxSize:    cfg.MaxSize,
		MaxAge:     cfg.MaxAge,
		MaxBackups: cfg.MaxBackups,
	}
	handlerOptions := &slog.HandlerOptions{
		Level:       getSlogLevel(cfg.Level),
		AddSource:   true,
		ReplaceAttr: replaceErrorAttr,
	}
	var h slog.Handler
	switch cfg.Format {
	case Text.String():
		h = slog.NewTextHandler(writer, handlerOptions)
	default:
		h = slog.NewJSONHandler(writer, handlerOptions)
	}
	// Refresh shared rules so existing DesensitizeHandlers (e.g. accessLog) hot-reload.
	UpdateDesensitizer(&cfg.Desensitize)
	return NewDesensitizeHandler(h)
}

// Standard logging methods: Info, Debug, Warn, Error
//
//go:noinline
func (l Logger) Info(msg string, kvs ...any) { l.log(slog.LevelInfo, msg, kvs...) }

//go:noinline
func (l Logger) Debug(msg string, kvs ...any) { l.log(slog.LevelDebug, msg, kvs...) }

//go:noinline
func (l Logger) Warn(msg string, kvs ...any) { l.log(slog.LevelWarn, msg, kvs...) }

//go:noinline
func (l Logger) Error(msg string, kvs ...any) { l.log(slog.LevelError, msg, kvs...) }

// withContext attaches a context to the logger for trace ID extraction.
//
//go:noinline
func (l *Logger) withContext(ctx context.Context) *Logger {
	return &Logger{
		ctx:        ctx,
		callerSkip: l.callerSkip,
		sourcePC:   l.sourcePC,
		slogger:    l.slogger,
	}
}

// WithCallerSkip adjusts the number of external wrapper frames to skip.
// This is useful when wrapping this logger in another package: use 1 to report
// the caller of your wrapper, 2 for the caller's caller, and so on.
//
//go:noinline
func (l *Logger) WithCallerSkip(skip int) *Logger {
	l.callerSkip = skip
	return l
}

// WithSourcePC returns a logger that uses pc as the slog source.
// Wrappers can use this when they already resolved the external caller.
//
//go:noinline
func (l *Logger) WithSourcePC(pc uintptr) *Logger {
	return &Logger{
		ctx:        l.ctx,
		callerSkip: l.callerSkip,
		sourcePC:   pc,
		slogger:    l.slogger,
	}
}

// log is the internal core method that gathers all metadata and writes the log.
//
//go:noinline
func (l Logger) log(level slog.Level, msg string, args ...any) {
	if !l.slogger.Enabled(l.ctx, level) {
		return
	}
	r := slog.NewRecord(time.Now(), level, msg, l.callerPC())
	r.Add(args...)

	// Inject Framework Metadata (Environment, Region, App Name)
	r.AddAttrs(
		slog.Any("app", constant.APP.Load()),
		slog.Any("region", constant.Region.Load()),
		slog.Any("az", constant.AZ.Load()),
		slog.Any("env", constant.Env.Load()),
		slog.Any("service", constant.ServiceName.Load()),
		slog.Any("version", constant.Version.Load()),
	)

	// Inject Distributed Tracing Information (TraceID and SpanID)
	traceCtx := trace.SpanContextFromContext(l.ctx)
	if traceCtx.TraceID().IsValid() {
		r.Add(slog.String("trace", traceCtx.TraceID().String()))
	}
	if traceCtx.SpanID().IsValid() {
		r.Add(slog.String("span", traceCtx.SpanID().String()))
	}

	l.slogger.Handler().Handle(l.ctx, r)
}

//go:noinline
func (l Logger) callerPC() uintptr {
	if l.sourcePC != 0 {
		return l.sourcePC
	}
	var pcs [maxCallerDepth]uintptr
	n := runtime.Callers(runtimeCallDepth, pcs[:])
	externalSkip := l.callerSkip

	for _, pc := range pcs[:n] {
		fn := runtime.FuncForPC(pc)
		if fn == nil || strings.HasPrefix(fn.Name(), loggerPrefix) {
			continue
		}
		if externalSkip <= 0 {
			return pc
		}
		externalSkip--
	}
	return 0
}

func funcPrefix(fn any) string {
	name := runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name()
	slash := strings.LastIndexByte(name, '/')
	dot := strings.IndexByte(name[slash+1:], '.')
	if dot < 0 {
		return name + "."
	}
	return name[:slash+1+dot+1]
}

// L is a shorthand for withContext on an existing Logger instance.
//
//go:noinline
func (l *Logger) L(ctx context.Context) *Logger {
	return l.withContext(ctx)
}

// Package-level shortcut functions for the global default logger.
//
//go:noinline
func Info(msg string, kvs ...any) { defaultLogger.Load().Info(msg, kvs...) }

//go:noinline
func Debug(msg string, kvs ...any) { defaultLogger.Load().Debug(msg, kvs...) }

//go:noinline
func Warn(msg string, kvs ...any) { defaultLogger.Load().Warn(msg, kvs...) }

//go:noinline
func Error(msg string, kvs ...any) { defaultLogger.Load().Error(msg, kvs...) }
