package monobuild

import "testing"

func TestEnvironmentExpands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MB_HOST", "host")
	t.Setenv("MB_OVERRIDE", "z-host")
	err := build(t, "", &BuildConfiguration{
		Label:       "a",
		directory:   dir,
		Commands:    []string{`echo "$MB_VAR $MB_HOST $MB_OVERRIDE" > out`},
		Environment: map[string]string{"MB_VAR": "marker", "MB_OVERRIDE": "a-marker"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := readOutput(t, dir), "marker host a-marker\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestEnvironmentIsWritable(t *testing.T) {
	err := build(t, "", &BuildConfiguration{
		Label:       "a",
		Commands:    []string{"export MB_VAR=2"},
		Environment: map[string]string{"MB_VAR": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
}
