package zaputils

import (
	"strings"

	"go.uber.org/zap/zapcore"
)

// StringToLevel converts a string representation of a log level to zapcore.Level.
func StringToLevel(level string) zapcore.Level {
	level = strings.ToLower(level)
	switch level {
	case "debug":
		return zapcore.DebugLevel
	case "info":
		return zapcore.InfoLevel
	case "warn":
		return zapcore.WarnLevel
	case "error":
		return zapcore.ErrorLevel
	case "dpanic":
		return zapcore.DPanicLevel
	case "panic":
		return zapcore.PanicLevel
	case "fatal":
		return zapcore.FatalLevel
	default:
		return zapcore.InvalidLevel // Default to invalid level if no match to be able to handle it gracefully
	}
}
