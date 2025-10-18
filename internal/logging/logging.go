// Package log provides centralized logging functionality for the StreamX addon.
// It includes structured logging, log buffering, and real-time log streaming capabilities.
package log

import (
	"fmt"
	"io"
	stdlog "log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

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

// LogEntry represents a single log entry
type LogEntry struct {
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"`
	Source    string    `json:"source"`
	Message   string    `json:"message"`
}

// LogBuffer manages a circular buffer of log entries
type LogBuffer struct {
	entries []LogEntry
	mutex   sync.RWMutex
	maxSize int
	pos     int
}

// Global log buffer instance
var logBuffer *LogBuffer
var bufferMutex sync.Mutex

// InitializeLogBuffer initializes the global log buffer
func InitializeLogBuffer(maxSize int) {
	bufferMutex.Lock()
	defer bufferMutex.Unlock()

	if logBuffer == nil {
		logBuffer = &LogBuffer{
			entries: make([]LogEntry, maxSize),
			maxSize: maxSize,
			pos:     0,
		}
	}
}

// GetLogBuffer returns the global log buffer
func GetLogBuffer() *LogBuffer {
	bufferMutex.Lock()
	defer bufferMutex.Unlock()

	if logBuffer == nil {
		// Initialize with default size if not already initialized
		logBuffer = &LogBuffer{
			entries: make([]LogEntry, 1000),
			maxSize: 1000,
			pos:     0,
		}
	}

	return logBuffer
}

// AddEntry adds a new log entry to the buffer
func (lb *LogBuffer) AddEntry(level, source, message string) {
	lb.mutex.Lock()
	defer lb.mutex.Unlock()

	entry := LogEntry{
		Timestamp: time.Now(),
		Level:     level,
		Source:    source,
		Message:   message,
	}

	lb.entries[lb.pos] = entry
	lb.pos = (lb.pos + 1) % lb.maxSize
}

// GetEntries returns all log entries in chronological order
func (lb *LogBuffer) GetEntries() []LogEntry {
	lb.mutex.RLock()
	defer lb.mutex.RUnlock()

	// Pre-allocate with estimated capacity to reduce allocations
	result := make([]LogEntry, 0, lb.maxSize)

	// Add entries from pos to end (newer entries)
	for i := lb.pos; i < lb.maxSize; i++ {
		if lb.entries[i].Message != "" {
			result = append(result, lb.entries[i])
		}
	}

	// Add entries from start to pos (older entries)
	for i := 0; i < lb.pos; i++ {
		if lb.entries[i].Message != "" {
			result = append(result, lb.entries[i])
		}
	}

	return result
}

// Clear clears all log entries
func (lb *LogBuffer) Clear() {
	lb.mutex.Lock()
	defer lb.mutex.Unlock()

	lb.entries = make([]LogEntry, lb.maxSize)
	lb.pos = 0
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

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("INFO", sourceTag(), msg)

	stdlog.Printf("%s %s %s", colorForLevel("info")+"[INFO]"+colorReset, "["+sourceTag()+"]", msg)
}

func Warnf(format string, args ...interface{}) {
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("WARN", sourceTag(), msg)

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

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("DEBUG", sourceTag(), msg)

	stdlog.Printf("%s %s %s", colorForLevel("debug")+"[DEBUG]"+colorReset, "["+sourceTag()+"]", msg)
}

func Errorf(format string, args ...interface{}) {
	msg := fmtMsg(format, args...)
	if msg == "" {
		return
	}

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("ERROR", sourceTag(), msg)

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

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("INFO", sourceTag(), msg)

	stdlog.Printf("%s %s %s", colorForLevel("info")+"[INFO]"+colorReset, "["+sourceTag()+"]", msg)
}

func Warn(args ...interface{}) {
	msg := strings.TrimSpace(fmt.Sprint(args...))
	if msg == "" {
		return
	}

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("WARN", sourceTag(), msg)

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

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("DEBUG", sourceTag(), msg)

	stdlog.Printf("%s %s %s", colorForLevel("debug")+"[DEBUG]"+colorReset, "["+sourceTag()+"]", msg)
}

func Error(args ...interface{}) {
	msg := strings.TrimSpace(fmt.Sprint(args...))
	if msg == "" {
		return
	}

	// Add to log buffer
	buffer := GetLogBuffer()
	buffer.AddEntry("ERROR", sourceTag(), msg)

	stdlog.Printf("%s %s %s", colorForLevel("error")+"[ERROR]"+colorReset, "["+sourceTag()+"]", msg)
}
