package methods

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"encoding/json/v2"
)

func TestCreateMarkerFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := CreateMarkerFile(".MONOBUILD"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(".MONOBUILD")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(content), "\n") {
		t.Fatalf("marker has no trailing newline: %q", content)
	}
	if err := CreateMarkerFile(".MONOBUILD"); err == nil {
		t.Fatal("existing marker was overwritten")
	}
}

func TestCreateMarkerFileQuotesLabel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), `a: "b" #c\d`)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if err := CreateMarkerFile(".MONOBUILD"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(".MONOBUILD")
	if err != nil {
		t.Fatal(err)
	}
	var marker struct {
		Label string `json:"label"`
	}
	if err := json.Unmarshal(content, &marker); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Base(dir); marker.Label != want {
		t.Fatalf("got label %q, want %q", marker.Label, want)
	}
}
