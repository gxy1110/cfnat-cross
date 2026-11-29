package scanner

import "testing"

func TestSplitDomain(t *testing.T) {
	cases := []struct{ in, host, path string }{
		{"cloudflaremirrors.com/debian", "cloudflaremirrors.com", "/debian"},
		{"https://example.com/a/b?c=1", "example.com", "/a/b?c=1"},
		{"example.com", "example.com", "/"},
		{"", "cloudflaremirrors.com", "/debian"},
		{"example.com:8443/x", "example.com", "/x"},
	}
	for _, c := range cases {
		h, p := splitDomain(c.in)
		if h != c.host || p != c.path {
			t.Fatalf("splitDomain(%q) = %q,%q", c.in, h, p)
		}
	}
}

func TestParseColo(t *testing.T) {
	cases := map[string]string{
		"8a1b2c3d4e5f-HKG": "HKG",
		"HKG":              "",
		"abc-sjc":          "SJC",
		"":                 "",
	}
	for in, want := range cases {
		if got := parseColo(in); got != want {
			t.Fatalf("parseColo(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestColoMatch(t *testing.T) {
	if !coloMatch("HKG", "hkg, SJC") {
		t.Fatal("should match case-insensitively")
	}
	if coloMatch("LAX", "HKG,SJC") {
		t.Fatal("should not match")
	}
}
