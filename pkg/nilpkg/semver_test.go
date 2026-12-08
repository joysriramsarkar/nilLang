package nilpkg

import "testing"

func TestParseSemver(t *testing.T) {
	valid := map[string]Semver{
		"0.1.0":    {0, 1, 0},
		"1.2.3":    {1, 2, 3},
		"10.20.30": {10, 20, 30},
	}
	for input, want := range valid {
		got, ok := ParseSemver(input)
		if !ok || got != want {
			t.Errorf("ParseSemver(%q) = %+v, %v; want %+v, true", input, got, ok, want)
		}
	}

	for _, input := range []string{"", "1.2", "1.2.3.4", "01.2.3", "1.2.x", "-1.2.3"} {
		if _, ok := ParseSemver(input); ok {
			t.Errorf("ParseSemver(%q) accepted an invalid version", input)
		}
	}
}

func TestVersionSatisfies(t *testing.T) {
	cases := []struct {
		version    string
		constraint string
		want       bool
	}{
		{"1.2.3", "1.2.3", true},
		{"1.2.4", "1.2.3", false},
		{"1.2.3", "*", true},
		{"1.2.3", "", true},
		{"1.9.0", "^1.2.3", true},
		{"2.0.0", "^1.2.3", false},
		{"0.2.9", "^0.2.3", true},
		{"0.3.0", "^0.2.3", false},
		{"0.0.3", "^0.0.3", true},
		{"0.0.4", "^0.0.3", false},
		{"1.2.9", "~1.2.3", true},
		{"1.3.0", "~1.2.3", false},
		{"2.0.0", ">=1.5.0", true},
		{"1.4.0", ">=1.5.0", false},
		{"1.9.0", ">=1.0.0 <2.0.0", true},
		{"2.0.0", ">=1.0.0 <2.0.0", false},
		{"1.2.3", "~>1.2.0", false},
	}

	for _, tc := range cases {
		if got := VersionSatisfies(tc.version, tc.constraint); got != tc.want {
			t.Errorf("VersionSatisfies(%q, %q) = %v, want %v", tc.version, tc.constraint, got, tc.want)
		}
	}
}
