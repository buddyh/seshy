package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/buddyh/seshy/internal/store"
	"github.com/klauspost/compress/zstd"
)

func TestCodexRolloutFormats(t *testing.T) {
	oldHome := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = oldHome })
	const target = "/work/seshy"
	const transcript = `{"type":"session_meta","payload":{"cwd":"/work/seshy"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"find the compressed rollout"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"found a fixture match"}]}}
`
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = encoder.Close() })
	paths := []string{
		"sessions/2026/08/01/rollout-active.jsonl",
		"sessions/2026/08/01/rollout-compressed.jsonl.zst",
		"archived_sessions/rollout-archived.jsonl.zst",
	}
	for _, path := range paths {
		file := filepath.Join(store.Home, ".codex", path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		data := []byte(transcript)
		if strings.HasSuffix(path, ".zst") {
			data = encoder.EncodeAll(data, nil)
		}
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sessions := collectCodex(target, false, false, TimeWindow{})
	if len(sessions) != len(paths) {
		t.Fatalf("got %d sessions, want %d", len(sessions), len(paths))
	}
	for _, session := range sessions {
		if strings.Contains(session.ID, ".jsonl") || strings.HasSuffix(session.ID, ".zst") {
			t.Errorf("session ID retains extension: %s", session.ID)
		}
		if got := FirstJSONLUser(session.Path); got != "find the compressed rollout" {
			t.Errorf("%s: first message = %q", session.ID, got)
		}
		if count, role, last := TranscriptInfo(session.Path); count != 1 || role != "assistant" || last != "found a fixture match" {
			t.Errorf("%s: transcript info = %d, %q, %q", session.ID, count, role, last)
		}
	}
	matches, err := Search(SearchOpts{Pattern: "fixture match", Dir: target, Agent: "codex"})
	if err != nil || len(matches) != len(paths) {
		t.Fatalf("search returned %d matches, want %d (error: %v)", len(matches), len(paths), err)
	}
}
