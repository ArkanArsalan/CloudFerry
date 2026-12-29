package update

import "testing"

func TestParseVersion(t *testing.T) {
	good := map[string]Version{
		"1.2.0":        {Major: 1, Minor: 2},
		"v1.2.0":       {Major: 1, Minor: 2},
		"v10.20.30":    {Major: 10, Minor: 20, Patch: 30},
		"1.2.0-rc1":    {Major: 1, Minor: 2, RC: 1, Pre: true},
		"v1.2.0-rc12":  {Major: 1, Minor: 2, RC: 12, Pre: true},
		"1.2.0-1":      {Major: 1, Minor: 2},
		"1.2.0-1.fc45": {Major: 1, Minor: 2},
	}
	for in, want := range good {
		if got, ok := ParseVersion(in); !ok || got != want {
			t.Errorf("ParseVersion(%q) = %+v, %v; want %+v", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "dev", "1.2", "v1.2.0-5-gabc123", "v1.2.0-rc1-3-gabc", "v1.2.0-dirty",
		"1.2.0-rc", "1.2.0-1.gabc", "1.2.0-1.fc45.dirty", "1.2.0.1", " 1.2.0", "1.2.0\n", "vv1.2.0", "99999999999999999999.0.0",
	} {
		if got, ok := ParseVersion(in); ok {
			t.Errorf("ParseVersion(%q) = %+v, true; want false", in, got)
		}
	}
}

func TestVersionLess(t *testing.T) {
	ordered := []string{"0.9.9", "1.0.0", "1.0.1", "1.2.0-rc1", "1.2.0-rc2", "1.2.0-rc10", "1.2.0", "1.10.0", "2.0.0"}
	for i, a := range ordered {
		for j, b := range ordered {
			va, _ := ParseVersion(a)
			vb, _ := ParseVersion(b)
			if got := va.Less(vb); got != (i < j) {
				t.Errorf("%s < %s = %v", a, b, got)
			}
		}
	}
}

func TestVersionString(t *testing.T) {
	for in, want := range map[string]string{"v1.2.0": "1.2.0", "v1.2.0-rc1": "1.2.0-rc1", "1.2.0-1": "1.2.0"} {
		v, _ := ParseVersion(in)
		if got := v.String(); got != want {
			t.Errorf("String of %q = %q, want %q", in, got, want)
		}
	}
}
