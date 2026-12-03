package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/buddyh/seshy/internal/store"
)

func testHome(t *testing.T) string {
	t.Helper()
	old := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = old })
	return store.Home
}

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const geminiChatFixture = `{
  "sessionId": "11111111-aaaa-bbbb-cccc-222222222222",
  "projectHash": "x",
  "messages": [
    {"id":"1","type":"info","content":"Tip: zebrafish"},
    {"id":"2","type":"user","content":[{"text":"How do I tune the quokka cache?"}]},
    {"id":"3","type":"gemini","content":"Raise the quokka capacity first.","model":"gemini-test"}
  ]
}`

func TestCollectAndSearchGemini(t *testing.T) {
	home := testHome(t)
	proj := "/work/demo"
	sum := sha256.Sum256([]byte(proj))
	hash := hex.EncodeToString(sum[:])
	writeTestFile(t, filepath.Join(home, ".gemini", "projects.json"), `{"projects":{"/work/demo":"demo"}}`)
	writeTestFile(t, filepath.Join(home, ".gemini", "tmp", hash, "chats", "session-2026-01-01T00-00-11111111.json"), geminiChatFixture)
	writeTestFile(t, filepath.Join(home, ".gemini", "tmp", "slug", ".project_root"), "/work/other\n")
	writeTestFile(t, filepath.Join(home, ".gemini", "tmp", "slug", "chats", "session-2026-01-02T00-00-33333333.json"),
		`{"sessionId":"33333333-0000-0000-0000-000000000000","messages":[{"type":"user","content":"other project"}]}`)
	writeTestFile(t, filepath.Join(home, ".gemini", "tmp", "slug", "chats", "session-2026-01-03T00-00-44444444.json"),
		`{"sessionId":"44444444-0000-0000-0000-000000000000","kind":"subagent","messages":[{"type":"user","content":"sub"}]}`)

	rows := CollectFiltered(CollectOpts{Dir: proj, Agent: "gemini"}, 0, false)
	if len(rows) != 1 {
		t.Fatalf("got %d sessions, want 1: %+v", len(rows), rows)
	}
	s := rows[0]
	if s.ID != "11111111-aaaa-bbbb-cccc-222222222222" || s.Dir != proj || s.Model != "gemini-test" || s.Msgs != 2 || !strings.Contains(s.Preview, "quokka cache") {
		t.Fatalf("unexpected session: %+v", s)
	}
	if all := CollectFiltered(CollectOpts{Agent: "gemini"}, 0, false); len(all) != 2 {
		t.Fatalf("global listing has %d sessions, want 2 (subagent chat excluded)", len(all))
	}

	got := ResumeArgv(s)
	if strings.Join(got, " ") != "gemini --resume "+s.ID {
		t.Fatalf("resume argv = %v", got)
	}

	matches, err := Search(SearchOpts{Pattern: "quokka capacity", Agent: "gemini"})
	if err != nil || len(matches) != 1 || !strings.Contains(matches[0].Snippet, "quokka capacity") {
		t.Fatalf("search = %+v, %v", matches, err)
	}
	if m, _ := Search(SearchOpts{Pattern: "zebrafish", Agent: "gemini"}); len(m) != 0 {
		t.Fatalf("info records must not be searchable: %+v", m)
	}
}

const agyTranscriptFixture = `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\nPlan the narwhal migration\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nlocal time: secretclock\n</ADDITIONAL_METADATA>"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","content":"Start with the narwhal schema."}
{"step_index":2,"source":"MODEL","type":"GENERIC","content":"tool output platypus"}
`

func TestCollectAndSearchAgyTranscripts(t *testing.T) {
	home := testHome(t)
	cli := filepath.Join(home, ".gemini", "antigravity-cli")
	writeTestFile(t, filepath.Join(cli, "cache", "last_conversations.json"), `{"/work/demo":"cli-latest"}`)
	// A CLI conversation that is not the directory's latest, an IDE one, and a mapped one.
	writeTestFile(t, filepath.Join(cli, "brain", "cli-older", ".system_generated", "logs", "transcript.jsonl"), agyTranscriptFixture)
	writeTestFile(t, filepath.Join(home, ".gemini", "antigravity", "brain", "ide-one", ".system_generated", "logs", "transcript.jsonl"), agyTranscriptFixture)
	writeTestFile(t, filepath.Join(cli, "brain", "cli-latest", ".system_generated", "logs", "transcript.jsonl"), agyTranscriptFixture)

	rows := CollectFiltered(CollectOpts{Agent: "agy"}, 0, false)
	ids := map[string]Session{}
	for _, r := range rows {
		ids[r.ID] = r
	}
	if len(rows) != 3 || ids["cli-older"].Preview != "Plan the narwhal migration" || ids["ide-one"].ID == "" {
		t.Fatalf("unexpected agy sessions: %+v", rows)
	}
	if got := CollectFiltered(CollectOpts{Dir: "/work/demo", Agent: "agy"}, 0, false); len(got) != 1 || got[0].ID != "cli-latest" {
		t.Fatalf("directory scope = %+v", got)
	}

	matches, err := Search(SearchOpts{Pattern: "narwhal schema", Agent: "agy"})
	if err != nil || len(matches) != 3 {
		t.Fatalf("search = %d matches, %v", len(matches), err)
	}
	for _, pattern := range []string{"platypus", "secretclock"} {
		if m, _ := Search(SearchOpts{Pattern: pattern, Agent: "agy"}); len(m) != 0 {
			t.Fatalf("%q is tool or metadata text and must not match: %+v", pattern, m)
		}
	}
}

func TestGeminiDuplicateChatsPreferKnownDirectory(t *testing.T) {
	home := testHome(t)
	proj := "/work/demo"
	sum := sha256.Sum256([]byte(proj))
	hash := hex.EncodeToString(sum[:])
	writeTestFile(t, filepath.Join(home, ".gemini", "tmp", hash, "chats", "session-2026-01-01T00-00-11111111.json"), geminiChatFixture)
	// Unknown-directory copy of the same chat, newer on disk.
	other := filepath.Join(home, ".gemini", "tmp", "orphan", "chats", "session-2026-01-01T00-00-11111111.json")
	writeTestFile(t, other, geminiChatFixture)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(other, future, future); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(home, ".gemini", "projects.json"), `{"projects":{"/work/demo":"demo"}}`)

	all := CollectFiltered(CollectOpts{Agent: "gemini"}, 0, false)
	if len(all) != 1 || all[0].Dir != proj {
		t.Fatalf("want one row with the known directory, got %+v", all)
	}
	if m, _ := Search(SearchOpts{Pattern: "quokka capacity", Agent: "gemini"}); len(m) != 1 {
		t.Fatalf("search double-counted: %d", len(m))
	}
	if scoped := CollectFiltered(CollectOpts{Dir: proj, Agent: "gemini"}, 0, false); len(scoped) != 1 {
		t.Fatalf("scoped listing = %+v", scoped)
	}
}
