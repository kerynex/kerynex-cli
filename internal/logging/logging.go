package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// SwitchableWriter is an io.Writer whose underlying file can be swapped at runtime.
// All writes are mutex-protected so the swap is safe for concurrent use.
type SwitchableWriter struct {
	mu   sync.Mutex
	file *os.File
}

// NewSwitchableWriter creates a SwitchableWriter backed by the given file.
func NewSwitchableWriter(f *os.File) *SwitchableWriter {
	return &SwitchableWriter{file: f}
}

func (w *SwitchableWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Write(p)
}

// SwitchTo closes the current file and opens a new one at the given path.
// The parent directory is created automatically.
func (w *SwitchableWriter) SwitchTo(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600) //nolint:gosec // path from config
	if err != nil {
		return err
	}
	w.mu.Lock()
	old := w.file
	w.file = f
	w.mu.Unlock()
	_ = old.Close()
	return nil
}

// Close closes the underlying file.
func (w *SwitchableWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Close()
}

// ParseLevel converts a config string to slog.Level.
// Supported values: debug, info, warn, error. Default: info.
func ParseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// Setup initializes the global slog default logger with a compact format.
// Output: "15:04:05.000 LEVEL file.go:42 msg key=val ..."
func Setup(w io.Writer, level slog.Level) {
	slog.SetDefault(slog.New(&compactHandler{w: w, level: level}))
}

type compactHandler struct {
	w     io.Writer
	level slog.Level
	attrs []slog.Attr
	group string
}

func (h *compactHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= h.level
}

func (h *compactHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder

	// Time (short, millisecond precision).
	b.WriteString(r.Time.Format("15:04:05.000"))

	// Level.
	b.WriteByte(' ')
	switch r.Level {
	case slog.LevelDebug:
		b.WriteString("DBG")
	case slog.LevelInfo:
		b.WriteString("INF")
	case slog.LevelWarn:
		b.WriteString("WRN")
	case slog.LevelError:
		b.WriteString("ERR")
	default:
		b.WriteString(r.Level.String())
	}

	// Source (file:line only).
	if r.PC != 0 {
		fs := runtime.CallersFrames([]uintptr{r.PC})
		f, _ := fs.Next()
		if f.File != "" {
			b.WriteByte(' ')
			b.WriteString(filepath.Base(f.File))
			b.WriteByte(':')
			fmt.Fprintf(&b, "%d", f.Line)
		}
	}

	// Message.
	b.WriteByte(' ')
	b.WriteString(r.Message)

	// Pre-set attrs from WithAttrs.
	for _, a := range h.attrs {
		writeAttr(&b, h.group, a)
	}

	// Record attrs.
	r.Attrs(func(a slog.Attr) bool {
		writeAttr(&b, h.group, a)
		return true
	})

	b.WriteByte('\n')
	_, err := io.WriteString(h.w, b.String())
	return err
}

func (h *compactHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &compactHandler{w: h.w, level: h.level, attrs: append(h.attrs, attrs...), group: h.group}
}

func (h *compactHandler) WithGroup(name string) slog.Handler {
	prefix := name
	if h.group != "" {
		prefix = h.group + "." + name
	}
	return &compactHandler{w: h.w, level: h.level, attrs: h.attrs, group: prefix}
}

func writeAttr(b *strings.Builder, group string, a slog.Attr) {
	if a.Equal(slog.Attr{}) {
		return
	}
	b.WriteByte(' ')
	if group != "" {
		b.WriteString(group)
		b.WriteByte('.')
	}
	b.WriteString(a.Key)
	b.WriteByte('=')
	b.WriteString(a.Value.String())
}
