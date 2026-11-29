package scanner

import (
	"testing"

	"cfnat-cross/internal/model"
)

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

func rankFixture() []model.Result {
	return []model.Result{
		{IP: "slow-fast", DelayMs: 200, SpeedMBps: 10},
		{IP: "fast-slow", DelayMs: 100, SpeedMBps: 1},
		{IP: "middle", DelayMs: 150, SpeedMBps: 5},
	}
}

func TestRankLatency(t *testing.T) {
	rs := rankFixture()
	rankResults(rs, "latency")
	if rs[0].IP != "fast-slow" || rs[1].IP != "middle" || rs[2].IP != "slow-fast" {
		t.Fatalf("latency order = %v", rs)
	}
}

func TestRankSpeed(t *testing.T) {
	rs := rankFixture()
	rankResults(rs, "speed")
	if rs[0].IP != "slow-fast" || rs[1].IP != "middle" || rs[2].IP != "fast-slow" {
		t.Fatalf("speed order = %v", rs)
	}
}

func TestRankScore(t *testing.T) {
	rs := rankFixture()
	rankResults(rs, "score")
	// 归一化后：slow-fast=0.4*1+0.6*(1-200/200)=0.4，
	// middle=0.4*0.5+0.6*(1-150/200)=0.35，fast-slow=0.4*0.1+0.6*0.5=0.34。
	if rs[0].IP != "slow-fast" || rs[1].IP != "middle" || rs[2].IP != "fast-slow" {
		t.Fatalf("score order = %v", rs)
	}
}

func TestRankUnknownModeFallsBackToLatency(t *testing.T) {
	rs := rankFixture()
	rankResults(rs, "bogus")
	if rs[0].IP != "fast-slow" {
		t.Fatalf("fallback order = %v", rs)
	}
}
