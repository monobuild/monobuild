package methods

import (
	"context"
	"log/slog"
	"testing"
)

func TestConfigureLogging(t *testing.T) {
	defer slog.SetDefault(slog.Default())
	if err := ConfigureLogging("warn"); err != nil {
		t.Fatal(err)
	}
	if slog.Default().Enabled(context.Background(), slog.LevelInfo) || !slog.Default().Enabled(context.Background(), slog.LevelWarn) {
		t.Error("warn: wrong levels enabled")
	}
	for _, name := range []string{"trace", "", "verbose"} {
		if err := ConfigureLogging(name); err == nil {
			t.Errorf("%q: expected error", name)
		}
	}
}
