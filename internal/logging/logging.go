package log

import (
    "fmt"
    "io"
    "os"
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
    fiblog.SetLevel(l)
}

// SetLevelFromString sets the underlying fiber log level from a string like "debug"/"info"/"warn".
func SetLevelFromString(level string) {
    switch strings.ToLower(strings.TrimSpace(level)) {
    case "debug", "0":
        fiblog.SetLevel(fiblog.LevelDebug)
    case "info", "1":
        fiblog.SetLevel(fiblog.LevelInfo)
    case "warn", "warning", "2":
        fiblog.SetLevel(fiblog.LevelWarn)
    case "error", "3":
        fiblog.SetLevel(fiblog.LevelError)
    case "fatal", "4":
        fiblog.SetLevel(fiblog.LevelFatal)
    default:
        // default to info
        fiblog.SetLevel(fiblog.LevelInfo)
    }
}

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

func Infof(format string, args ...interface{}) {
    msg := fmtMsg(format, args...)
    if msg == "" {
        return
    }
    fiblog.Infof("%s", msg)
}

func Warnf(format string, args ...interface{}) {
    msg := fmtMsg(format, args...)
    if msg == "" {
        return
    }
    fiblog.Warnf("%s", msg)
}

func Debugf(format string, args ...interface{}) {
    msg := fmtMsg(format, args...)
    if msg == "" {
        return
    }
    fiblog.Debugf("%s", msg)
}

func Errorf(format string, args ...interface{}) {
    msg := fmtMsg(format, args...)
    if msg == "" {
        return
    }
    fiblog.Errorf("%s", msg)
}

func Fatalf(format string, args ...interface{}) {
    msg := fmtMsg(format, args...)
    if msg == "" {
        return
    }
    fiblog.Fatalf("%s", msg)
}

func Info(args ...interface{}) {
    msg := strings.TrimSpace(fmt.Sprint(args...))
    if msg == "" {
        return
    }
    fiblog.Info(msg)
}

func Warn(args ...interface{}) {
    msg := strings.TrimSpace(fmt.Sprint(args...))
    if msg == "" {
        return
    }
    fiblog.Warn(msg)
}

func Debug(args ...interface{}) {
    msg := strings.TrimSpace(fmt.Sprint(args...))
    if msg == "" {
        return
    }
    fiblog.Debug(msg)
}

func Error(args ...interface{}) {
    msg := strings.TrimSpace(fmt.Sprint(args...))
    if msg == "" {
        return
    }
    fiblog.Error(msg)
}


