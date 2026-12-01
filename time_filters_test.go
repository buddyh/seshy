package main

import (
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestParseTimeBound(t *testing.T) {
	location := time.FixedZone("EST", -5*3600)
	now := time.Date(2026, 12, 1, 13, 15, 0, 0, location)
	today := time.Date(2026, 12, 1, 0, 0, 0, 0, location)
	for _, tc := range []struct {
		input string
		until bool
		want  time.Time
	}{
		{"TODAY", false, today},
		{"today", true, today.AddDate(0, 0, 1)},
		{"yesterday", false, today.AddDate(0, 0, -1)},
		{"yesterday", true, today},
		{"2026-11-30", true, today},
		{"2026-12-01T18:15:00Z", true, now},
		{"-7d", false, now.Add(-7 * 24 * time.Hour)},
		{"24h", false, now.Add(-24 * time.Hour)},
	} {
		got, err := parseTimeBound(tc.input, now, tc.until)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("%q until=%v: %s, %v (want %s)", tc.input, tc.until, got, err, tc.want)
		}
	}
}

func TestTimeWindowFlags(t *testing.T) {
	now := time.Date(2026, 12, 1, 13, 15, 0, 0, time.UTC)
	parse := func(args ...string) *cobra.Command {
		t.Helper()
		cmd := &cobra.Command{Use: "test"}
		attachTimeFlags(cmd)
		if err := cmd.ParseFlags(args); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	w, err := timeWindow(parse("--days", "7", "--until", "yesterday"), now)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Since.Equal(now.Add(-7*24*time.Hour)) ||
		!w.Contains(w.Since) || w.Contains(w.Until) || w.Contains(w.Since.Add(-time.Nanosecond)) {
		t.Errorf("unexpected window: %+v", w)
	}
	for _, args := range [][]string{
		{"--since", "invalid"},
		{"--until", "2026-02-30"},
		{"--days", "0"},
		{"--days", "9999999999"},
		{"--days", "7", "--since", "-8d"},
		{"--since", "today", "--until", "yesterday"},
	} {
		if _, err := timeWindow(parse(args...), now); err == nil {
			t.Errorf("invalid arguments accepted: %v", args)
		}
	}
}
