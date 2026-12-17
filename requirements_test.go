package monobuild

import (
	"context"
	"errors"
	"io"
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

func TestRequirementsHosts(t *testing.T) {
	c := requirementsBuild(t)
	c.Hosts = [][]string{{"os:linux", "signing"}, {"os:plan9", "xcode"}} // ios needs all three labels on one host
	err := c.Setup("")
	var unmet *UnmetError
	if !errors.As(err, &unmet) || unmet.Labels != nil || !strings.Contains(err.Error(), "any host") {
		t.Fatalf("got %v", err)
	}
	if want := []string{"ios: no host has all of the labels os:plan9, xcode, signing", "app: depends on ios"}; !slices.Equal(unmet.Reasons, want) {
		t.Fatalf("reasons %q, want %q", unmet.Reasons, want)
	}
	c.Hosts = append(c.Hosts, []string{"os:plan9", "xcode", "signing"})
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
}

func TestExecute(t *testing.T) {
	c := requirementsBuild(t)
	c.Hosts = [][]string{{"os:plan9", "xcode", "signing"}}
	var mu sync.Mutex
	var ran []string
	c.Execute = func(_ context.Context, configuration *BuildConfiguration, stdout, _ io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		ran = append(ran, configuration.Label)
		_, err := io.WriteString(stdout, configuration.Label)
		return err
	}
	var out strings.Builder
	c.Stdout = &out
	c.Prepare = func(context.Context, *BuildConfiguration, []string) ([]string, error) {
		return nil, errors.New("not with Execute")
	}
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(ran)
	if !slices.Equal(ran, []string{"app", "docs", "go", "ios"}) || out.Len() != len("appdocsgoios") {
		t.Fatalf("ran %v, output %q", ran, out.String())
	}
	c.Execute = func(context.Context, *BuildConfiguration, io.Writer, io.Writer) error {
		return errors.New("host failed")
	}
	if err := c.Run(); err == nil || !strings.Contains(err.Error(), "host failed") {
		t.Fatalf("got %v", err)
	}
}
