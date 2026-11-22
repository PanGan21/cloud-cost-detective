package program

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"unicode"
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

// clean makes a text of the program safe to show on one line (section 5.11.6, rule 8). A line break or a tab
// becomes a space. Other control and format characters, for example ESC or U+202E, go away. Bytes that are not
// UTF-8 become U+FFFD.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.In(r, unicode.Cc, unicode.Cf):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "\uFFFD"))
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
