package methods

import (
	"os"
	"strings"
	"testing"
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
