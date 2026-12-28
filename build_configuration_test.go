package monobuild

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidConfiguration(t *testing.T) {
	if err := NewMonoBuild(".").AddBuildConfiguration(&BuildConfiguration{}); err == nil {
		t.Fatal("configuration without label was not rejected")
	}
}

func TestConfigurationToSkip(t *testing.T) {
	c := NewMonoBuild(".")

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "first stage",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
		skip: true,
	})

	/* this is a call to a private method
	 * therefore this does not classify as a black box test for
	 * the api */
	if err := c.createStages(); err != nil {
		t.Log("There should be stages")
		t.FailNow()
	}

	if 1 != len(c.stages) {
		t.Log("there should be one stage")
		t.FailNow()
	}

	if err := c.stages[0].Configurations[0].run(context.Background(), c.stages[0]); err != nil {
		t.Log("there should be no error because the build configuration should be skipped")
		t.Logf("error returned: %s", err)
		t.FailNow()
	}
}

func TestSkipNoDependencies(t *testing.T) {
	c := NewMonoBuild(".")

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "first stage",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "main",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	if err := c.Setup("main"); err != nil {
		t.Logf("setup returned error: %s", err)
		t.FailNow()
	}

	numberOfConfigurations := 0
	for _, stage := range c.stages {
		for _, config := range stage.Configurations {
			if !config.skip {
				numberOfConfigurations++
			}
		}
	}

	if numberOfConfigurations != 1 {
		t.Log("only one configuration should be active")
		t.FailNow()
	}
}

func TestSkipWithDependency(t *testing.T) {
	c := NewMonoBuild(".")

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "first stage",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:        "main",
		directory:    ".",
		Dependencies: []string{"sub"},
		Commands:     []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "sub",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	if err := c.Setup("main"); err != nil {
		t.Logf("setup returned error: %s", err)
		t.FailNow()
	}

	numberOfConfigurations := 0
	for _, stage := range c.stages {
		for _, config := range stage.Configurations {
			if !config.skip {
				numberOfConfigurations++
			}
		}
	}

	if numberOfConfigurations != 2 {
		t.Log("dependencies should be executed")
		t.FailNow()
	}
}

func TestSkipWithIndirectDependency(t *testing.T) {
	c := NewMonoBuild(".")

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "first stage",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:        "main",
		directory:    ".",
		Dependencies: []string{"sub"},
		Commands:     []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:        "sub",
		directory:    ".",
		Commands:     []string{"echo ${MY_SECRET_VAR}"},
		Dependencies: []string{"sub-sub"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	c.AddBuildConfiguration(&BuildConfiguration{
		Label:     "sub-sub",
		directory: ".",
		Commands:  []string{"echo ${MY_SECRET_VAR}"},
		Environment: map[string]string{
			"MY_SECRET_VAR": "hello",
		},
	})

	if err := c.Setup("main"); err != nil {
		t.Logf("setup returned error: %s", err)
		t.FailNow()
	}

	numberOfConfigurations := 0
	for _, stage := range c.stages {
		for _, config := range stage.Configurations {
			if !config.skip {
				numberOfConfigurations++
			}
		}
	}

	if numberOfConfigurations != 3 {
		t.Log("indirect dependencies should be executed")
		t.FailNow()
	}
}

func writeBuildMarker(t *testing.T, dir, marker string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DefaultMarkerName), []byte(marker), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestMarkerLoopRunsInOrder(t *testing.T) {
	t.Setenv("MONOBUILD_ITEM", "host")
	dir := t.TempDir()
	writeBuildMarker(t, filepath.Join(dir, "prep"), `{
		"label": "prep",
		"commands": ["printf 'prep:<%s>\\n' \"$MONOBUILD_ITEM\""]
	}`)
	writeBuildMarker(t, dir, `{
		"label": "build",
		"dependencies": ["prep"],
		"environment": {"MONOBUILD_ITEM": "not-the-current-item", "PREFIX": "compile"},
		"commands": [
			"printf '%s:<%s>\\n' \"$PREFIX\" \"$MONOBUILD_ITEM\"",
			"printf 'check:<%s>\\n' \"$MONOBUILD_ITEM\""
		],
		"loops": {"values": ["DE", "FR Montréal", "$LITERAL; data", ""]}
	}`)

	var output bytes.Buffer
	c := NewMonoBuild(dir)
	c.Stdout = &output
	if err := c.LoadConfigurations(); err != nil {
		t.Fatal(err)
	}
	if err := c.Setup("build"); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err != nil {
		t.Fatal(err)
	}
	want := "prep:<host>\ncompile:<DE>\ncheck:<DE>\ncompile:<FR Montréal>\ncheck:<FR Montréal>\n" +
		"compile:<$LITERAL; data>\ncheck:<$LITERAL; data>\ncompile:<>\ncheck:<>\n"
	if output.String() != want {
		t.Fatalf("output = %q; want %q", output.String(), want)
	}
}

func TestMarkerLoopStopsAtFirstError(t *testing.T) {
	dir := t.TempDir()
	writeBuildMarker(t, dir, `{
		"label": "build",
		"commands": [
			"printf 'try:%s\\n' \"$MONOBUILD_ITEM\"",
			"test \"$MONOBUILD_ITEM\" != broken",
			"printf 'ok:%s\\n' \"$MONOBUILD_ITEM\""
		],
		"loops": {"values": ["first", "broken", "last"]}
	}`)

	var output bytes.Buffer
	c := NewMonoBuild(dir)
	c.Stdout = &output
	if err := c.LoadConfigurations(); err != nil {
		t.Fatal(err)
	}
	if err := c.Setup(""); err != nil {
		t.Fatal(err)
	}
	if err := c.Run(); err == nil || !strings.Contains(err.Error(), "loop iteration 2") {
		t.Fatalf("run returned %v; want the second iteration's failure", err)
	}
	if got, want := output.String(), "try:first\nok:first\ntry:broken\n"; got != want {
		t.Fatalf("output = %q; want %q", got, want)
	}
}

func TestMarkerLoopRejectsInvalidValues(t *testing.T) {
	for _, tc := range []struct{ name, loops, want string }{
		{"missing", `{}`, "loops.values must not be empty"},
		{"empty", `{"values":[]}`, "loops.values must not be empty"},
		{"cannot pass NUL in an environment variable", `{"values":["bad\u0000value"]}`, "loops.values[0] contains a NUL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeBuildMarker(t, dir, `{"label":"build","loops":`+tc.loops+`}`)
			if err := NewMonoBuild(dir).LoadConfigurations(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadConfigurations returned %v; want %q", err, tc.want)
			}
		})
	}
}
