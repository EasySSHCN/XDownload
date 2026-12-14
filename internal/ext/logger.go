package ext

import (
	"fmt"
	"io"
	"sync"
)

// Logger writes "[author@name] msg" lines to an injected io.Writer. The
// injection point keeps tests deterministic and lets the host route
// extension logs anywhere (file, webui console, ...).
type Logger struct {
	prefix string
	mu     *sync.Mutex
	w      io.Writer
}

// NewLogger returns a logger prefixed with [author@name]. A nil writer
// discards output; the mutex is shared per logger instance so concurrent
// lines never interleave mid-line.
func NewLogger(w io.Writer, author, name string) *Logger {
	if w == nil {
		w = io.Discard
	}
	return &Logger{
		prefix: "[" + author + "@" + name + "] ",
		mu:     &sync.Mutex{},
		w:      w,
	}
}

// Printf writes one formatted line.
func (l *Logger) Printf(format string, args ...interface{}) {
	l.println(fmt.Sprintf(format, args...))
}

// Println writes one line (args joined like fmt.Sprintln semantics minus
// the trailing newline duplication).
func (l *Logger) Println(args ...interface{}) {
	l.println(fmt.Sprint(args...))
}

func (l *Logger) println(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintln(l.w, l.prefix+line)
}
