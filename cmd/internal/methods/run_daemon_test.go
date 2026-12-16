package methods

import (
	"strings"
	"testing"
)

func TestCheckLabels(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeFiles(t, map[string]string{".MONOBUILD": `{"label": "ios", "requires": ["xcode"]}`})
	o := Options{Marker: ".MONOBUILD"}
	if err := checkLabels(dir, o, nil); err != nil {
		t.Errorf("a daemon without labels: %v", err)
	}
	if err := checkLabels(dir, o, []string{"os:linux"}); err == nil || !strings.Contains(err.Error(), "-skip-unmet") {
		t.Errorf("missing xcode: %v", err)
	}
	o.SkipUnmet = true
	if err := checkLabels(dir, o, []string{"os:linux"}); err != nil {
		t.Errorf("skip unmet: %v", err)
	}
	o.SkipUnmet = false
	if err := checkLabels(dir, o, []string{"xcode"}); err != nil {
		t.Errorf("all labels there: %v", err)
	}
}
