package daemon

import (
	"crypto/rand"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHistorySurvivesRestart(t *testing.T) {
	history := filepath.Join(t.TempDir(), "history")
	root := t.TempDir()
	useHistory := func(cfg *Config) { cfg.History.Directory, cfg.AllowedRoots = history, []string{root} }

	first := startDaemon(t, useHistory)
	build := first.create(t, first.workspace(t, `{"label": "a", "commands": ["echo kept"]}`))
	first.events(t, build.ID)
	if err := first.stop(); err != nil {
		t.Fatal(err)
	}

	second := startDaemon(t, useHistory)
	if got := second.get(t, build.ID); got.Status != StatusSucceeded || got.Stages[0].Configurations[0].Status != ConfigurationSucceeded {
		t.Fatalf("build after restart %+v", got)
	}
	if got := output(second.events(t, build.ID), "stdout"); got != "kept\n" {
		t.Fatalf("output after restart %q", got)
	}
	list := decode[BuildList](t, second.do(t, http.MethodGet, "/v1/builds", nil))
	if len(list.Items) != 1 || list.Items[0].ID != build.ID {
		t.Fatalf("list %+v", list)
	}
}

func TestHistoryRecoversUnfinishedBuild(t *testing.T) {
	history := filepath.Join(t.TempDir(), "history")
	st, err := newStore(history, 7)
	if err != nil {
		t.Fatal(err)
	}
	id := rand.Text()
	if err := st.save(Build{ID: id, Status: StatusRunning, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	d := startDaemon(t, func(cfg *Config) { cfg.History.Directory = history })
	if got := d.get(t, id); got.Status != StatusFailed || got.Error != "the daemon stopped" {
		t.Fatalf("got %+v", got)
	}
}

func TestHistoryDisabled(t *testing.T) {
	history := filepath.Join(t.TempDir(), "history")
	d := startDaemon(t, func(cfg *Config) { cfg.History = HistoryConfig{Disabled: true, Directory: history} })
	build := d.create(t, d.workspace(t, `{"label": "a"}`))
	d.events(t, build.ID)
	if _, err := os.Stat(history); !os.IsNotExist(err) {
		t.Fatalf("history written: %v", err)
	}
}
