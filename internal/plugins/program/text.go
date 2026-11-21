package program

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"unicode/utf8"
)

// maxText is the largest text of a test line or a note, in characters (section 5.11.6, rule 8).
const maxText = 500

// logWriter writes each line of the standard error of a program to the log with the level debug. It replaces the
// secret of the connection with [secret] first. go-plugin writes to it from more than one goroutine.
type logWriter struct {
	log    *slog.Logger
	plugin string
	secret string
	mu     sync.Mutex
	buf    []byte
}

func (w *logWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, b...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(b), nil
		}
		w.line(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
}

// flush writes the last line when it has no line end.
func (w *logWriter) flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.line(string(w.buf))
		w.buf = nil
	}
}

func (w *logWriter) line(text string) {
	text = strings.TrimSuffix(text, "\r")
	if text == "" {
		return
	}
	w.log.Debug("connector program output", "plugin", w.plugin, "line", redact(text, w.secret))
}

func redact(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, "[secret]")
}

// limitText cuts a text to maxText characters. A longer text ends with "…".
func limitText(text string) string {
	if utf8.RuneCountInString(text) <= maxText {
		return text
	}
	return string([]rune(text)[:maxText-1]) + "…"
}

// sentence makes a text of the program end with a full stop.
func sentence(text string) string {
	if !strings.HasSuffix(text, ".") && !strings.HasSuffix(text, "…") {
		text += "."
	}
	return text
}
