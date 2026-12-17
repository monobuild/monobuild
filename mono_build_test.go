package monobuild

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateStages(t *testing.T) {
	c := NewMonoBuild(".")

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:        "first stage",
		directory:    ".",
		Dependencies: []string{"other"},
		Commands:     []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})
	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "other",
		directory: ".",
		Commands:  []string{"echo other"},
	})

	if err := c.Setup(""); err != nil {
		t.FailNow()
	}

	//if err := c.Run(); err != nil {
	//	t.FailNow()
	//}

	if 2 != len(c.stages) {
		t.Log("there should be two stages")
		t.Fail()
	}
}

func TestSetupTwice(t *testing.T) {
	c := NewMonoBuild(".")
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "a"})
	for range 2 {
		if err := c.Setup(""); err != nil {
			t.Fatal(err)
		}
	}
	if len(c.stages) != 1 {
		t.Fatalf("got %d stages, want 1", len(c.stages))
	}
}

func TestSetupResetsLimit(t *testing.T) {
	c := NewMonoBuild(".")
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "a"})
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "b"})
	_ = c.Setup("a")
	_ = c.Setup("")
	if c.configurations["b"].skip {
		t.Fatal("b is still skipped after Setup without limit")
	}
}

func TestSetupSkipDependencies(t *testing.T) {
	c := NewMonoBuild(".")
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "a", Requires: []string{"missing"}})
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "b", Dependencies: []string{"a"}})
	c.SkipDependencies = true
	if err := c.Setup("b"); err != nil {
		t.Fatal(err) // a is skipped, so its missing label does not count
	}
	if !c.configurations["a"].skip || c.configurations["b"].skip {
		t.Fatal("only b must run")
	}
}

func TestSetupUnknownLimit(t *testing.T) {
	c := NewMonoBuild(".")
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "a"})
	if err := c.Setup("nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestSetupCircularDependency(t *testing.T) {
	c := NewMonoBuild(".")
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "a", Dependencies: []string{"b"}})
	_ = c.AddBuildConfiguration(&BuildConfiguration{Label: "b", Dependencies: []string{"a"}})
	if err := c.Setup(""); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadConfigurations(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, DefaultMarkerName), []byte(`{"label": "sub"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c := NewMonoBuild(dir)
	if err := c.LoadConfigurations(); err != nil {
		t.Fatal(err)
	}
	if bc := c.configurations["sub"]; bc == nil || bc.directory != sub {
		t.Fatalf("marker in %s not loaded: %v", sub, c.configurations)
	}
}

func TestLoadConfigurationsMissingBaseDirectory(t *testing.T) {
	if err := NewMonoBuild(filepath.Join(t.TempDir(), "missing")).LoadConfigurations(); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadConfigurationsYAMLMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DefaultMarkerName), []byte("label: a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := NewMonoBuild(dir).LoadConfigurations(); err == nil || !strings.Contains(err.Error(), "mb-cli migrate") {
		t.Fatalf("got %v, want a hint to mb-cli migrate", err)
	}
}
