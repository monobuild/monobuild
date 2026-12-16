package methods

import (
	"os"
	"testing"
)

func TestCreateMarkerFile(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := CreateMarkerFile(".MONOBUILD"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(".MONOBUILD"); err != nil {
		t.Fatal(err)
	}
	if err := CreateMarkerFile(".MONOBUILD"); err == nil {
		t.Fatal("existing marker was overwritten")
	}
}
