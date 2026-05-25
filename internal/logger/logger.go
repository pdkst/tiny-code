package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
)

type Logger struct {
	inner *log.Logger
}

func New(root string, stdout bool) (*Logger, error) {
	logPath := filepath.Join(root, ".tinycode", "logs", "tiny-code.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	var writer io.Writer = file
	if stdout {
		writer = io.MultiWriter(os.Stdout, file)
	}
	return &Logger{inner: log.New(writer, "tiny-code ", log.LstdFlags|log.Lmicroseconds)}, nil
}

func (l *Logger) Infof(format string, args ...any) {
	l.inner.Printf("INFO "+format, args...)
}

func (l *Logger) Errorf(format string, args ...any) {
	l.inner.Printf("ERROR "+format, args...)
}
