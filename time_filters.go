package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/buddyh/seshy/internal/agents"
	"github.com/spf13/cobra"
)

const maxRelativeDays = math.MaxInt64 / int64(24*time.Hour)

func attachTimeFlags(cmd *cobra.Command) {
	cmd.Flags().String("since", "", "earliest session mtime (ISO date, today, yesterday, -7d, or 24h)")
	cmd.Flags().String("until", "", "latest session mtime (includes the whole day for dates)")
	cmd.Flags().Int64("days", 0, "sessions modified in the last N days (shorthand for --since -Nd)")
}

func timeWindow(cmd *cobra.Command, now time.Time) (agents.TimeWindow, error) {
	var window agents.TimeWindow
	since, _ := cmd.Flags().GetString("since")
	until, _ := cmd.Flags().GetString("until")
	days, _ := cmd.Flags().GetInt64("days")
	var err error
	if cmd.Flags().Changed("days") {
		if cmd.Flags().Changed("since") {
			return window, fmt.Errorf("--days and --since cannot be combined")
		}
		if days < 1 || days > maxRelativeDays {
			return window, fmt.Errorf("--days must be between 1 and %d", maxRelativeDays)
		}
		window.Since = now.Add(-time.Duration(days) * 24 * time.Hour)
	} else if cmd.Flags().Changed("since") {
		window.Since, err = parseTimeBound(since, now, false)
		if err != nil {
			return window, fmt.Errorf("--since: %w", err)
		}
	}
	if cmd.Flags().Changed("until") {
		window.Until, err = parseTimeBound(until, now, true)
		if err != nil {
			return window, fmt.Errorf("--until: %w", err)
		}
	}
	if !window.Since.IsZero() && !window.Until.IsZero() && !window.Since.Before(window.Until) {
		return window, fmt.Errorf("--since or --days must start before --until")
	}
	return window, nil
}

func parseTimeBound(input string, now time.Time, endOfDay bool) (time.Time, error) {
	value := strings.ToLower(strings.TrimSpace(input))
	var day time.Time
	switch value {
	case "today", "yesterday":
		day = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if value == "yesterday" {
			day = day.AddDate(0, 0, -1)
		}
	default:
		day, _ = time.ParseInLocation(time.DateOnly, value, now.Location())
	}
	if !day.IsZero() {
		if endOfDay {
			day = day.AddDate(0, 0, 1)
		}
		return day, nil
	}
	if instant, err := time.Parse(time.RFC3339, strings.TrimSpace(input)); err == nil {
		return instant, nil
	}
	ago := strings.TrimPrefix(value, "-")
	if n, ok := strings.CutSuffix(ago, "d"); ok {
		if days, err := strconv.ParseInt(n, 10, 64); err == nil && days >= 0 && days <= maxRelativeDays {
			return now.Add(-time.Duration(days) * 24 * time.Hour), nil
		}
	} else if duration, err := time.ParseDuration(ago); err == nil && duration >= 0 {
		return now.Add(-duration), nil
	}
	return time.Time{}, fmt.Errorf("invalid time %q (use YYYY-MM-DD, RFC3339, today, yesterday, -7d, or 24h)", input)
}
