package methods

import (
	"fmt"
	"log/slog"
	"os"
)

// ConfigureLogging sets the default logger from a level name: debug, info, warn or error
func ConfigureLogging(name string) error {
	var level slog.Level
	if err := level.UnmarshalText([]byte(name)); err != nil {
		return fmt.Errorf("log level: %w", err)
	}
	SetLogger(level)
	return nil
}

// SetLogger writes JSON to stderr, so that stdout keeps only the build output
func SetLogger(level slog.Level) {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		AddSource: true,
		Level:     level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey && len(groups) == 0 {
				a.Value = slog.TimeValue(a.Value.Time().UTC())
			}
			return a
		},
	})))
}
