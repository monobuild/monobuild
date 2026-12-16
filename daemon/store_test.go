package daemon

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *store {
	t.Helper()
	st, err := newStore(filepath.Join(t.TempDir(), "history"), 7)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestStoreRoundTrip(t *testing.T) {
	st := newTestStore(t)
	info := Build{ID: rand.Text(), Status: StatusSucceeded, CreatedAt: time.Now().UTC()}
	if err := st.save(info); err != nil {
		t.Fatal(err)
	}
	log, err := st.eventLog(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = log.WriteString(`{"type":"output","data":"hi"}` + "\n" + `{"type":"fin`) // incomplete last line after a crash
	_ = log.Close()

	got, events, err := st.load(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != info.ID || len(events) != 1 || events[0].Data != "hi" {
		t.Fatalf("got %+v %+v", got, events)
	}
}

func TestStoreRejectsInvalidID(t *testing.T) {
	st := newTestStore(t)
	if _, err := st.loadInfo("../../etc"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("got %v", err)
	}
}

func TestStorePrune(t *testing.T) {
	st := newTestStore(t)
	now := time.Now().UTC()
	old, recent := Build{ID: rand.Text(), CreatedAt: now.AddDate(0, 0, -8)}, Build{ID: rand.Text(), CreatedAt: now.AddDate(0, 0, -6)}
	for _, info := range []Build{old, recent} {
		if err := st.save(info); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.prune(now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(st.dir, old.ID)); !os.IsNotExist(err) {
		t.Fatal("old build not deleted")
	}
	if _, err := st.loadInfo(recent.ID); err != nil {
		t.Fatalf("recent build: %v", err)
	}
}

func TestStoreRecover(t *testing.T) {
	st := newTestStore(t)
	info := Build{ID: rand.Text(), Status: StatusRunning, CreatedAt: time.Now().UTC(), Stages: []Stage{{Label: "Stage 0", Configurations: []Configuration{
		{Label: "a", Status: ConfigurationRunning}, {Label: "b", Status: ConfigurationPending}, {Label: "c", Status: ConfigurationSucceeded},
	}}}}
	if err := st.save(info); err != nil {
		t.Fatal(err)
	}
	if err := st.recover(time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	got, _ := st.loadInfo(info.ID)
	if got.Status != StatusFailed || got.Error == "" || got.FinishedAt == nil {
		t.Fatalf("build %+v", got)
	}
	want := []ConfigurationStatus{ConfigurationFailed, ConfigurationNotRun, ConfigurationSucceeded}
	for i, c := range got.Stages[0].Configurations {
		if c.Status != want[i] {
			t.Errorf("%s: %s, want %s", c.Label, c.Status, want[i])
		}
	}
}
