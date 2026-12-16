package methods

import "testing"

func TestCompatible(t *testing.T) {
	for _, test := range []struct {
		a, b string
		want bool
	}{
		{"1.2.0", "1.3.1", true},
		{"v1.2.0", "1.0.0", true},
		{"1.2.0", "2.0.0", false},
		{"develop", "2.0.0", true},
		{"1.0.0", "develop", true},
	} {
		if got := compatible(test.a, test.b); got != test.want {
			t.Errorf("compatible(%q, %q) = %v", test.a, test.b, got)
		}
	}
}
