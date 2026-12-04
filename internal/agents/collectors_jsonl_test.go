package agents

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/buddyh/seshy/internal/store"
)

func TestCollectClaudeGlobalProtectedDirectories(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	childCache.Clear()
	t.Cleanup(childCache.Clear)
	previousHome := store.Home
	store.Home = home
	t.Cleanup(func() { store.Home = previousHome })

	expected := make(map[string]string)
	for _, tt := range []struct {
		id, parent string
		protected  bool
	}{
		{"desktop", "Desktop", true},
		{"documents", "Documents", true},
		{"downloads", "Downloads", true},
		{"icloud", filepath.Join("Library", "Mobile Documents"), true},
		{"repo", filepath.Join("repos", "Documents"), false},
		{"similar", "Documents-work", false},
	} {
		cwd := filepath.Join(home, tt.parent, "project-name")
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		encoded := store.EncodeClaude(cwd)
		folder := filepath.Join(home, ".claude", "projects", encoded)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, tt.id+".jsonl"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		expected[tt.id] = cwd
		if tt.protected && runtime.GOOS == "darwin" {
			expected[tt.id] = filepath.Join(home, tt.parent, "project", "name")
		}
	}

	for _, session := range collectClaude("", false, true, TimeWindow{}) {
		if want, ok := expected[session.ID]; !ok || session.Dir != want {
			t.Errorf("session %s directory = %q, want %q", session.ID, session.Dir, want)
		}
		delete(expected, session.ID)
	}
	if len(expected) > 0 {
		t.Errorf("missing sessions: %v", expected)
	}
}
