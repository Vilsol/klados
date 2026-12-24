package logging

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/Vilsol/slox"
	"github.com/lmittmann/tint"
)

func Setup() context.Context {
	level, unknown := levelFromEnv()

	timeFormat := time.Kitchen
	if level == slog.LevelDebug {
		// Debug logs are read as timelines (docs/REALTIME_REDESIGN.md, section 21).
		timeFormat = "15:04:05.000"
	}
	handler := tint.NewHandler(os.Stderr, &tint.Options{
		Level:      level,
		TimeFormat: timeFormat,
	})

	logger := slog.New(handler)
	slog.SetDefault(logger)
	if unknown != "" {
		logger.Warn("KLADOS_LOG_LEVEL is none of debug, info, warn and error; logging at info", "value", unknown)
	}

	return slox.Into(context.Background(), logger)
}

func levelFromEnv() (level slog.Level, unknown string) {
	env := os.Getenv("KLADOS_LOG_LEVEL")
	switch strings.ToLower(env) {
	case "", "info":
		return slog.LevelInfo, ""
	case "debug":
		return slog.LevelDebug, ""
	case "warn", "warning":
		return slog.LevelWarn, ""
	case "error":
		return slog.LevelError, ""
	}
	return slog.LevelInfo, env
}
