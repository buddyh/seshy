package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/buddyh/seshy/internal/store"
)

func TestSearchTermModesAndNoise(t *testing.T) {
	s := Session{Tool: "claude", Path: transcriptFile(t,
		textRecord("user", "<available_skills>Gambrinus CTF orbit watcher help</available_skills>"),
		textRecord("assistant", "<system-reminder>Gambrinus CTF</system-reminder> try something else"),
		textRecord("user", "<system-reminder>ignore this</system-reminder> Orbit CRM help-thread watcher"),
		textRecord("assistant", "We named it \"Smart Queue\" for retry"),
		textRecord("assistant", "The team approved the Gambrinus weekly CTF workflow"),
	)}
	tests := []struct {
		name string
		opts SearchOpts
		want string
	}{
		{"unordered case-insensitive terms", SearchOpts{Pattern: "orbit help thread WATCHER"}, "Orbit CRM help-thread watcher"},
		{"mixed quoted phrase and term", SearchOpts{Pattern: `"help-thread" Orbit`}, "Orbit CRM help-thread watcher"},
		{"escaped quotation", SearchOpts{Pattern: `"\"Smart Queue\"" retry`}, `"Smart Queue"`},
		{"real hit after boilerplate", SearchOpts{Pattern: "Gambrinus CTF"}, "Gambrinus weekly CTF"},
		{"partial matches do not qualify", SearchOpts{Pattern: "Gambrinus watcher"}, ""},
		{"phrase must be contiguous", SearchOpts{Pattern: `"Gambrinus CTF"`}, ""},
		{"literal search remains case-sensitive", SearchOpts{Pattern: "orbit CRM", Literal: true}, ""},
		{"literal case-insensitive search", SearchOpts{Pattern: "orbit crm", Literal: true, IgnoreCase: true}, "Orbit CRM"},
		{"regex search", SearchOpts{Pattern: "orbit.*watcher", Regex: true, IgnoreCase: true}, "Orbit CRM help-thread watcher"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := compileSearch(tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			got, hits := searchOne(s, q, false, false)
			if tt.want == "" {
				if hits != 0 {
					t.Errorf("unexpected match: %q", got)
				}
				return
			}
			if hits == 0 || !strings.Contains(got, tt.want) || strings.Contains(got, "ignore this") {
				t.Errorf("snippet = %q, hits = %d, want %q", got, hits, tt.want)
			}
		})
	}
}

func TestSearchRelevanceAndRecentOrder(t *testing.T) {
	oldHome := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = oldHome })
	dir := "/work"
	folder := filepath.Join(store.Home, ".claude", "projects", store.EncodeClaude(dir))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	fixtures := []struct {
		id, prompt, reply string
		age               time.Duration
	}{
		{"focused", "orbit help thread watcher", "orbit watcher for the help thread", 24 * time.Hour},
		{"latest", "unrelated recap", "orbit help-thread watcher", 0},
	}
	for _, fixture := range fixtures {
		path := filepath.Join(folder, fixture.id+".jsonl")
		transcript := `{"type":"user","message":{"role":"user","content":"` + fixture.prompt + `"}}` + "\n" + textRecord("assistant", fixture.reply) + "\n"
		if err := os.WriteFile(path, []byte(transcript), 0600); err != nil {
			t.Fatal(err)
		}
		mtime := now.Add(-fixture.age)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	opts := SearchOpts{Dir: dir, Pattern: "orbit help thread watcher", Limit: 1}
	for _, order := range []struct{ sort, first string }{{"relevance", "focused"}, {"recent", "latest"}} {
		opts.Sort = order.sort
		matches, err := Search(opts)
		if err != nil || len(matches) != 1 || matches[0].ID != order.first {
			t.Fatalf("sort %s = %+v, %v, want %s", opts.Sort, matches, err, order.first)
		}
	}
}

func TestSessionWindowFiltersBeforeLimit(t *testing.T) {
	oldHome := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = oldHome })
	const dir = "/work/window"
	folder := filepath.Join(store.Home, ".claude", "projects", store.EncodeClaude(dir))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	middle := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for _, fixture := range []struct {
		id string
		at time.Time
	}{
		{"old", middle.Add(-24 * time.Hour)},
		{"included", middle},
		{"excluded-end", middle.Add(time.Hour)},
	} {
		path := filepath.Join(folder, fixture.id+".jsonl")
		if err := os.WriteFile(path, []byte(textRecord("user", "test time window")+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, fixture.at, fixture.at); err != nil {
			t.Fatal(err)
		}
	}
	window := TimeWindow{Since: middle, Until: middle.Add(time.Hour)}
	for _, scope := range []string{dir, ""} {
		sessions := CollectFiltered(CollectOpts{Dir: scope, Agent: "claude", Window: window}, 1, scope != "")
		if len(sessions) != 1 || sessions[0].ID != "included" {
			t.Errorf("collect %q returned %+v", scope, sessions)
		}
	}
	matches, err := Search(SearchOpts{Dir: dir, Pattern: "time window", Window: window})
	if err != nil || len(matches) != 1 || matches[0].ID != "included" {
		t.Fatalf("search returned %+v, %v", matches, err)
	}
}

func TestFoldedSearchAllocationsAndUTF8(t *testing.T) {
	term := newSearchTerm("keyword", true)
	data := []byte(strings.Repeat("unrelated text ", 200) + "KEYWORD")
	if got := term.index(data); got != len(data)-len("KEYWORD") {
		t.Fatalf("folded match at %d", got)
	}
	if got := testing.AllocsPerRun(100, func() { term.index(data) }); got != 0 {
		t.Errorf("ASCII matcher allocates %.1f times per scan", got)
	}
	text := strings.Repeat("界", 70) + "Keyword" + strings.Repeat("λ", 170)
	pos := term.index([]byte(text))
	snippet := excerpt(text, pos)
	if pos < 0 || !utf8.ValidString(snippet) || !strings.Contains(snippet, "Keyword") || strings.ContainsRune(snippet, utf8.RuneError) {
		t.Fatalf("Unicode match: %d %q", pos, snippet)
	}
}
