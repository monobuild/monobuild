package monobuild

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
)

// requirementsBuild has go (no requirements), ios (needs labels this host lacks), app (depends on ios) and docs (depends on go)
func requirementsBuild(t *testing.T) *MonoBuild {
	t.Helper()
	c := NewMonoBuild(t.TempDir())
	c.Labels = HostLabels("signing")
	for _, bc := range []*BuildConfiguration{
		{Label: "go", Commands: []string{"true"}, Requires: []string{"signing"}},
		{Label: "ios", Commands: []string{"true"}, Requires: []string{"os:plan9", "xcode", "signing"}},
		{Label: "app", Commands: []string{"true"}, Dependencies: []string{"ios"}},
		{Label: "docs", Commands: []string{"true"}, Dependencies: []string{"go"}},
	} {
		if err := c.AddBuildConfiguration(bc); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestRequirementsUnmet(t *testing.T) {
	c := requirementsBuild(t)
	err := c.Setup("")
	var unmet *UnmetError
	if !errors.As(err, &unmet) {
		t.Fatalf("got %v, want *UnmetError", err)
	}
	if want := []string{"ios: missing labels os:plan9, xcode", "app: depends on ios"}; !slices.Equal(unmet.Reasons, want) {
		t.Fatalf("reasons %q, want %q", unmet.Reasons, want)
	}
	if !strings.Contains(err.Error(), "signing") || c.Run() == nil {
		t.Errorf("the error names no host labels, or Run works after a failed Setup: %v", err)
	}
	if err := c.Setup("docs"); err != nil { // the limit leaves out ios and app
		t.Errorf("limit to docs: %v", err)
	}
}

func TestRequirementsSkipUnmet(t *testing.T) {
	c := requirementsBuild(t)
	c.SkipUnmet = true
	var mu sync.Mutex
	got := map[string]string{}
	c.OnEvent = func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		switch e.Type {
		case EventConfigurationUnmet:
			got[e.Configuration] = "unmet: " + e.Err.Error()
		case EventConfigurationFinished:
			got[e.Configuration] = "finished"
		}
	}
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"go": "finished", "docs": "finished", "ios": "unmet: missing labels os:plan9, xcode", "app": "unmet: depends on ios"}
	for label, w := range want {
		if got[label] != w {
			t.Errorf("%s: got %q, want %q", label, got[label], w)
		}
	}
	if c.configurations["app"].Unmet() != "depends on ios" || c.configurations["go"].Unmet() != "" {
		t.Error("Unmet does not match")
	}
}

func TestRequirementsInvalidLabel(t *testing.T) {
	for _, label := range []string{"", " xcode"} {
		if err := NewMonoBuild(t.TempDir()).AddBuildConfiguration(&BuildConfiguration{Label: "a", Requires: []string{label}}); err == nil {
			t.Errorf("%q accepted", label)
		}
	}
}
