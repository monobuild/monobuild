package monobuild

import "testing"

func TestRunReturnsCommandError(t *testing.T) {
	dir := t.TempDir()
	err := build(t, "", &BuildConfiguration{Label: "a", directory: dir, Commands: []string{"exit 3", "echo ran > out"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if got := readOutput(t, dir); got != "" {
		t.Fatalf("command after failure ran: %q", got)
	}
}

func TestRunReturnsParseError(t *testing.T) {
	dir := t.TempDir()
	err := build(t, "", &BuildConfiguration{Label: "a", directory: dir, Commands: []string{"echo (", "echo ran > out"}})
	if err == nil {
		t.Fatal("expected error")
	}
	if got := readOutput(t, dir); got != "" {
		t.Fatalf("command after parse error ran: %q", got)
	}
}

func TestRunStopsAfterParallelError(t *testing.T) {
	dir := t.TempDir()
	err := build(t, "",
		&BuildConfiguration{Label: "a", Parallel: true, Commands: []string{"exit 3"}},
		&BuildConfiguration{Label: "b", Parallel: true, directory: dir, Commands: []string{"echo b >> out"}},
		&BuildConfiguration{Label: "next", Dependencies: []string{"a"}, directory: dir, Commands: []string{"echo next >> out"}},
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if got := readOutput(t, dir); got != "b\n" {
		t.Fatalf("got %q, want only the other parallel configuration to run", got)
	}
}

func TestSyncOrderIsSorted(t *testing.T) {
	dir := t.TempDir()
	var configurations []*BuildConfiguration
	for _, label := range []string{"d", "b", "a", "c"} {
		configurations = append(configurations, &BuildConfiguration{Label: label, directory: dir, Commands: []string{"echo " + label + " >> out"}})
	}
	if err := build(t, "", configurations...); err != nil {
		t.Fatal(err)
	}
	if got := readOutput(t, dir); got != "a\nb\nc\nd\n" {
		t.Fatalf("got %q", got)
	}
}
