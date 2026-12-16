package monobuild

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// newBuild returns a build with the configurations added
func newBuild(t *testing.T, configurations ...*BuildConfiguration) *MonoBuild {
	t.Helper()
	c := NewMonoBuild(".")
	for _, bc := range configurations {
		if err := c.AddBuildConfiguration(bc); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestStdio(t *testing.T) {
	var stdout, stderr bytes.Buffer
	c := newBuild(t, &BuildConfiguration{Label: "a", Commands: []string{"read x; echo out $x; echo err >&2"}})
	c.Stdin, c.Stdout, c.Stderr = strings.NewReader("in\n"), &stdout, &stderr
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "out in\n" || stderr.String() != "err\n" {
		t.Fatalf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

func TestPrepare(t *testing.T) {
	var stdout bytes.Buffer
	c := newBuild(t,
		&BuildConfiguration{Label: "a", Commands: []string{"echo $MB_PREPARED $MB_BOTH"}, Environment: map[string]string{"MB_BOTH": "marker"}},
		&BuildConfiguration{Label: "skipped"},
	)
	c.Stdout = &stdout
	var prepared []string
	c.Prepare = func(_ context.Context, bc *BuildConfiguration, env []string) ([]string, error) {
		prepared = append(prepared, bc.Label)
		return append(env, "MB_PREPARED=yes", "MB_BOTH=prepare"), nil
	}
	if err := c.Setup("a"); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "yes marker\n" {
		t.Fatalf("got %q", stdout.String())
	}
	if !slices.Equal(prepared, []string{"a"}) {
		t.Fatalf("Prepare called for %v, want only a", prepared)
	}
}

func TestPrepareError(t *testing.T) {
	var stdout bytes.Buffer
	c := newBuild(t, &BuildConfiguration{Label: "a", Commands: []string{"echo ran"}})
	c.Stdout = &stdout
	errPrepare := errors.New("no tools")
	c.Prepare = func(context.Context, *BuildConfiguration, []string) ([]string, error) { return nil, errPrepare }
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); !errors.Is(err, errPrepare) {
		t.Fatalf("got %v, want %v", err, errPrepare)
	}
	if stdout.Len() != 0 {
		t.Fatalf("commands ran after Prepare error: %q", stdout.String())
	}
}

func TestEvents(t *testing.T) {
	c := newBuild(t,
		&BuildConfiguration{Label: "a"},
		&BuildConfiguration{Label: "b", Dependencies: []string{"a"}, Commands: []string{"exit 1"}},
		&BuildConfiguration{Label: "c"},
	)
	var events []Event
	c.OnEvent = func(e Event) { events = append(events, e) }
	if err := c.Setup("b"); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err == nil {
		t.Fatal("expected error")
	}
	want := []Event{
		{Type: EventStageStarted, Stage: "Stage 0"},
		{Type: EventConfigurationStarted, Stage: "Stage 0", Configuration: "a"},
		{Type: EventConfigurationFinished, Stage: "Stage 0", Configuration: "a"},
		{Type: EventConfigurationSkipped, Stage: "Stage 0", Configuration: "c"},
		{Type: EventStageStarted, Stage: "Stage 1"},
		{Type: EventConfigurationStarted, Stage: "Stage 1", Configuration: "b"},
		{Type: EventConfigurationFinished, Stage: "Stage 1", Configuration: "b"},
	}
	if len(events) != len(want) || events[len(events)-1].Err == nil {
		t.Fatalf("got %+v", events)
	}
	for i := range want {
		events[i].Err = nil
		if events[i] != want[i] {
			t.Fatalf("event %d: got %+v, want %+v", i, events[i], want[i])
		}
	}
}

func TestRunContextCancel(t *testing.T) {
	c := newBuild(t, &BuildConfiguration{Label: "a", Parallel: true, Commands: []string{"sleep 30"}})
	started := make(chan struct{})
	var once sync.Once
	c.OnEvent = func(e Event) {
		if e.Type == EventConfigurationStarted {
			once.Do(func() { close(started) })
		}
	}
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	begin := time.Now()
	err := c.RunContext(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if d := time.Since(begin); d > 5*time.Second {
		t.Fatalf("cancel took %s", d)
	}
}
