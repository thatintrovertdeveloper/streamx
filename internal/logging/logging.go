package log

import (
	"fmt"
	"io"
	stdlog "log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	fiblog "github.com/gofiber/fiber/v2/log"
)

// Re-export Level type and constants from fiber log for compatibility
type Level = fiblog.Level

const (
	LevelDebug = fiblog.LevelDebug
	LevelInfo  = fiblog.LevelInfo
	LevelWarn  = fiblog.LevelWarn
	LevelError = fiblog.LevelError
	LevelFatal = fiblog.LevelFatal
)

// SetLevel sets the underlying fiber log level
func SetLevel(l Level) {
	// Set both fiber logger level and our local threshold
	fiblog.SetLevel(l)
	minLevel = l
}

// SetLevelFromString sets the underlying fiber log level from a string like "debug"/"info"/"warn".
func SetLevelFromString(level string) {
	// Use SetLevel to ensure both fiber and our threshold are updated
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug", "0":
		SetLevel(LevelDebug)
	case "info", "1":
		SetLevel(LevelInfo)
	case "warn", "warning", "2":
		SetLevel(LevelWarn)
	case "error", "3":
		SetLevel(LevelError)
	case "fatal", "4":
		SetLevel(LevelFatal)
	default:
		// default to info
		SetLevel(LevelInfo)
	}
}

// minLevel is the minimum log level that will be emitted by this package.
// Messages with a level lower than minLevel are suppressed.
var minLevel Level = LevelInfo

// SetOutput forwards output destination when needed
func SetOutput(w io.Writer) {
	// fiber log does not expose SetOutput publicly in all versions; fallback to os.Stdout if nil
	if w == nil {
		return
	}
	// Best-effort: set OS Stdout (used by middleware and fiber logger)
	if f, ok := w.(*os.File); ok {
		os.Stdout = f
	}
}

// helper: formatted message guard
func fmtMsg(format string, args ...interface{}) string {
	if format == "" {
		return strings.TrimSpace(fmt.Sprint(args...))
	}
	return strings.TrimSpace(fmt.Sprintf(format, args...))
}

// ANSI color codes for terminal output
const (
	colorReset  = "\x1b[0m"
	colorRed    = "\x1b[31m"
	colorGreen  = "\x1b[32m"
	colorYellow = "\x1b[33m"
	colorCyan   = "\x1b[36m"
)

func colorForLevel(level string) string {
	switch strings.ToLower(level) {
	case "debug":
		return colorCyan
	case "warn", "warning":
		return colorYellow
	case "error", "fatal":
		return colorRed
	default:
		return colorGreen
	}
}

func init() {
	// Force standard logger to use date + time (seconds precision) and short file
	// This ensures container logs show timestamps up to seconds (no microseconds)
	// Do not include file:line in the std log prefix; we show the service name
	// via our own formatted message (sourceTag) instead.
	stdlog.SetFlags(stdlog.Ldate | stdlog.Ltime)
}

// derive a short source tag from the original caller file name (without extension)
func sourceTag() string {
	// skip 2 frames: this function + logging wrapper -> caller is the original caller
	_, file, _, ok := runtime.Caller(2)
	if !ok || file == "" {
		return "unknown"
	}
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func Infof(format string, args ...interface{}) {
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("info")+"[INFO]"+colorReset, "["+sourceTag()+"]", msg)
}

func Warnf(format string, args ...interface{}) {
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("warn")+"[WARN]"+colorReset, "["+sourceTag()+"]", msg)
}

func Debugf(format string, args ...interface{}) {
	// Respect configured minimum level: skip debug messages unless explicitly enabled
	if minLevel > LevelDebug {
		return
	}
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("debug")+"[DEBUG]"+colorReset, "["+sourceTag()+"]", msg)
}

func Errorf(format string, args ...interface{}) {
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("error")+"[ERROR]"+colorReset, "["+sourceTag()+"]", msg)
}

func Fatalf(format string, args ...interface{}) {
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}
	stdlog.Fatalf("%s %s %s", colorForLevel("fatal")+"[FATAL]"+colorReset, "["+sourceTag()+"]", msg)
}

func Info(args ...interface{}) {
	msg := strings.TrimSpace(fmt.Sprint(args...))
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("info")+"[INFO]"+colorReset, "["+sourceTag()+"]", msg)
}

func Warn(args ...interface{}) {
	msg := strings.TrimSpace(fmt.Sprint(args...))
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("warn")+"[WARN]"+colorReset, "["+sourceTag()+"]", msg)
}

func Debug(args ...interface{}) {
	// Respect configured minimum level: skip debug messages unless explicitly enabled
	if minLevel > LevelDebug {
		return
	}
	msg := strings.TrimSpace(fmt.Sprint(args...))
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("debug")+"[DEBUG]"+colorReset, "["+sourceTag()+"]", msg)
}

func Error(args ...interface{}) {
	msg := strings.TrimSpace(fmt.Sprint(args...))
	if msg == "" {
		return
	}
	stdlog.Printf("%s %s %s", colorForLevel("error")+"[ERROR]"+colorReset, "["+sourceTag()+"]", msg)
}
