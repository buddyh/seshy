package agents

import (
	"slices"
	"sort"
	"sync"
	"time"
)

// TimeWindow filters by the last modification time of a session.
type TimeWindow struct {
	Since time.Time // inclusive
	Until time.Time // exclusive
}

// Contains reports whether mtime falls within the supplied bounds.
func (w TimeWindow) Contains(mtime time.Time) bool {
	return (w.Since.IsZero() || !mtime.Before(w.Since)) &&
		(w.Until.IsZero() || mtime.Before(w.Until))
}

// CollectOpts selects sessions before transcript previews or searches run.
type CollectOpts struct {
	Dir    string // empty selects every directory
	Sub    bool
	Agent  string
	Window TimeWindow
}

type collector struct {
	agent string
	read  func(target string, sub, global bool, window TimeWindow) []Session
}

var collectors = []collector{
	{"claude", collectClaude}, {"codex", collectCodex}, {"grok", collectGrok},
	{"pi", collectPi}, {"opencode", collectOpenCode}, {"agy", collectAgy}, {"droid", collectDroid},
	{"gemini", collectGemini},
}

// Filter controls which sessions are hidden from every listing. It is set once
// from user config at startup; the zero value hides nothing (default behavior).
var Filter struct {
	// HideClaudeHeadless drops Claude sessions started with `claude -p` / the
	// Agent SDK (entrypoint "sdk-cli").
	HideClaudeHeadless bool
	// HideCodexExec drops Codex sessions started via `codex exec` (source "exec").
	HideCodexExec bool
}

// Collect lists sessions for a single directory (newest-first), keeping the
// newest num per agent. Pass sub to include subdirectories.
func Collect(target string, num int, sub bool) []Session {
	return gather(CollectOpts{Dir: target, Sub: sub}, num, 0, true, false)
}

// CollectGlobal lists the most-recent sessions across ALL directories on the
// machine — every agent, every repo — newest-first, capped at num overall.
func CollectGlobal(num int) []Session {
	return gather(CollectOpts{}, num, num, true, true)
}

// CollectIndex lists every session across all agents and directories,
// newest-first and uncapped, WITHOUT reading file contents for previews. It is
// the fast index meant for tooling (search skills, pipelines) that only needs
// each session's path, agent, dir, mtime, id, and resume command.
func CollectIndex() []Session {
	return CollectFiltered(CollectOpts{}, 0, false)
}

// CollectFiltered returns newest-first sessions that match the requested scope.
// num limits each agent, with 0 meaning unlimited.
func CollectFiltered(o CollectOpts, num int, previews bool) []Session {
	return gather(o, num, 0, previews, o.Dir == "")
}

// gather runs the selected collectors concurrently, applies limits, then
// fills previews for the survivors.
func gather(o CollectOpts, perAgent, overall int, fillPrev, global bool) []Session {
	results := make([][]Session, len(collectors))
	var wg sync.WaitGroup
	for i, c := range collectors {
		if o.Agent != "" && o.Agent != c.agent {
			continue
		}
		wg.Go(func() {
			rows := c.read(o.Dir, o.Sub, global, o.Window)
			if o.Window != (TimeWindow{}) {
				rows = slices.DeleteFunc(rows, func(row Session) bool { return !o.Window.Contains(row.Mtime) })
			}
			sort.SliceStable(rows, func(a, b int) bool { return rows[a].Mtime.After(rows[b].Mtime) })
			if perAgent > 0 && len(rows) > perAgent {
				rows = rows[:perAgent]
			}
			results[i] = rows
		})
	}
	wg.Wait()

	var merged []Session
	for _, r := range results {
		merged = append(merged, r...)
	}
	sort.SliceStable(merged, func(a, b int) bool { return merged[a].Mtime.After(merged[b].Mtime) })
	if overall > 0 && len(merged) > overall {
		merged = merged[:overall]
	}
	if !fillPrev {
		return merged
	}
	FillPreviews(merged)
	return merged
}

// FillPreviews resolves the first-user-message preview for each session in ss
// that does not already have one, concurrently and in place. Sessions whose
// preview was already filled by their collector are left untouched.
func FillPreviews(ss []Session) {
	var pw sync.WaitGroup
	sem := make(chan struct{}, 24)
	for i := range ss {
		if ss[i].preFilled || ss[i].Preview != "" {
			continue
		}
		pw.Add(1)
		go func(i int) {
			defer pw.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ss[i].Preview = FirstJSONLUser(ss[i].Path)
		}(i)
	}
	pw.Wait()
}
