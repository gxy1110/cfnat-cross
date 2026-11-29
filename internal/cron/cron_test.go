package cron

import (
	"testing"
	"time"
)

func TestNextEverySixHours(t *testing.T) {
	expr, err := Parse("0 */6 * * *")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 29, 12, 31, 0, 0, time.Local)
	next := expr.Next(base)
	want := time.Date(2026, 11, 29, 18, 0, 0, 0, time.Local)
	if !next.Equal(want) {
		t.Fatalf("next = %v, want %v", next, want)
	}
}

func TestNextWeekday(t *testing.T) {
	expr, err := Parse("30 8 * * MON")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 29, 12, 0, 0, 0, time.Local) // Sunday
	next := expr.Next(base)
	if next.Weekday() != time.Monday || next.Hour() != 8 || next.Minute() != 30 {
		t.Fatalf("unexpected next: %v", next)
	}
}

func TestParseFieldRangeStep(t *testing.T) {
	expr, err := Parse("*/15 9-18 1,15 * *")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 29, 7, 0, 0, 0, time.Local)
	next := expr.Next(base)
	if next.Hour() != 9 || next.Minute() != 0 || next.Day() != 1 {
		t.Fatalf("unexpected next: %v", next)
	}
}

func TestParseInvalid(t *testing.T) {
	for _, s := range []string{"", "* * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * * 8"} {
		if _, err := Parse(s); err == nil {
			t.Fatalf("expected error for %q", s)
		}
	}
}

func TestParseInterval(t *testing.T) {
	cases := map[string]time.Duration{
		"30m": 30 * time.Minute,
		"6h":  6 * time.Hour,
		"1d":  24 * time.Hour,
		"90s": 90 * time.Second,
	}
	for in, want := range cases {
		got, err := ParseInterval(in)
		if err != nil || got != want {
			t.Fatalf("ParseInterval(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := ParseInterval("abc"); err == nil {
		t.Fatal("expected error")
	}
}
