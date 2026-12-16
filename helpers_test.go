package monobuild

import (
	"os"
	"path/filepath"
	"testing"
)

// build adds the configurations, runs Setup and Run and returns the Run error
func build(t *testing.T, limitTo string, configurations ...*BuildConfiguration) error {
	t.Helper()
	c := NewMonoBuild(".")
	for _, bc := range configurations {
		if err := c.AddBuildConfiguration(bc); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Setup(limitTo); err != nil {
		t.Fatal(err)
	}
	return c.Run()
}

// readOutput returns the content of the file "out" in dir
func readOutput(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "out"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}
