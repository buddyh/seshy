package agents

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/buddyh/seshy/internal/store"
)

func TestViewContextAndRedaction(t *testing.T) {
	oldHome := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = oldHome })
	dir := "/project/view"
	folder := filepath.Join(store.Home, ".claude", "projects", store.EncodeClaude(dir))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	const fake = "ghp_exampleonlynotarealsecret"
	records := []string{
		textRecord("user", "outside initial window"),
		textRecord("assistant", "Token: "+fake),
		textRecord("user", "<system-reminder>injected setup</system-reminder>"),
		textRecord("user", "Start the RATE LIMITER after a retry"),
		textRecord("assistant", "following response"),
		textRecord("user", "outside end window"),
	}
	path := filepath.Join(folder, "abcde-first.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(records, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}

	o := ViewOpts{ID: "claude:abcde", Around: `"rate limiter" retry`, Context: 1, Scope: CollectOpts{Dir: dir}}
	view, err := View(o)
	if err != nil || view.Session.ID != "abcde-first" || len(view.Messages) != 3 {
		t.Fatalf("view: %+v, %v", view, err)
	}
	if strings.Contains(view.Messages[0].Text, fake) || !strings.Contains(view.Messages[0].Text, redacted) ||
		!view.Messages[1].Match || view.Messages[2].Text != "following response" {
		t.Errorf("unexpected view window: %+v", view.Messages)
	}

	o.Raw = true
	view, err = View(o)
	if err != nil || !strings.Contains(view.Messages[0].Text, fake) {
		t.Fatalf("raw view: %+v, %v", view, err)
	}
	o.Context = 0
	view, err = View(o)
	if err != nil || len(view.Messages) != 1 || !view.Messages[0].Match {
		t.Fatalf("zero context: %+v, %v", view, err)
	}
	o.Around, o.Context = "", 1
	view, err = View(o)
	if err != nil || len(view.Messages) != 2 || view.Messages[1].Text != "outside end window" {
		t.Fatalf("latest view: %+v, %v", view, err)
	}
	o.Around = "absent phrase"
	if _, err := View(o); err == nil {
		t.Fatal("returned an unrelated window for an absent query")
	}
	if err := os.WriteFile(filepath.Join(folder, "abcde-second.jsonl"), []byte(records[0]), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := View(o); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous ID returned %v", err)
	}
}

func TestOpenCodeViewMatchesBeforeClippingAndRedaction(t *testing.T) {
	oldHome := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = oldHome })
	path := filepath.Join(store.Home, ".local", "share", "opencode", "opencode.db")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, query := range []string{
		"CREATE TABLE session (id TEXT, directory TEXT, title TEXT, time_updated INTEGER, model TEXT, cost REAL)",
		"CREATE TABLE message (id TEXT, session_id TEXT, data TEXT, time_created INTEGER)",
		"CREATE TABLE part (id TEXT, session_id TEXT, message_id TEXT, data TEXT, time_created INTEGER)",
		`INSERT INTO session VALUES ('example', '/project', 'Example', 20, 'fixture', 0)`,
		`INSERT INTO message VALUES ('m1', 'example', '{"role":"assistant"}', 20)`,
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	const fake = "sample_key_not_a_real_credential"
	body := strings.Repeat("long turn details ", 5000) + "late anchor and api_key=" + fake
	part, err := json.Marshal(map[string]string{"type": "text", "text": body})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO part VALUES ('p1', 'example', 'm1', ?, 20)", string(part)); err != nil {
		t.Fatal(err)
	}
	for _, around := range []string{"late anchor", "api_key"} {
		view, err := View(ViewOpts{ID: "opencode:example", Around: around, Context: 0})
		if err != nil || len(view.Messages) != 1 {
			t.Fatalf("view %q: %+v, %v", around, view, err)
		}
		got := view.Messages[0]
		if !got.Match || !got.Truncated || !strings.Contains(got.Text, "late anchor") ||
			!strings.Contains(got.Text, redacted) || strings.Contains(got.Text, fake) {
			t.Errorf("view %q missed or leaked the anchor: %+v", around, got)
		}
	}
}

func TestRedactCredentialForms(t *testing.T) {
	for _, value := range []string{
		"sk-proj-fixture_not_a_valid_key123",
		"ghp_fixture_not_a_real_token123",
		"xoxb-000000-example-token",
		"Bearer fixtureAccessToken12",
		"eyJfakeHeader.eyJfakePayload.fixtureSignature",
		"-----BEGIN RSA PRIVATE KEY-----\nfixture-key-material\n-----END RSA PRIVATE KEY-----",
		"postgresql://fixtureuser:fixturepass@db.example.test:5432/demo",
		`OPENAI_API_KEY="a fake value"`,
		`"client_secret":"fixture-secret"`,
		"password=abc",
		"token=1234",
	} {
		got := redactText("before\n" + value + "\nafter")
		if got != "before\n"+redacted+"\nafter" {
			t.Errorf("incorrect redaction of fixture: %q", got)
		}
	}
}

func TestSearchRedactsBeforeClippingAndRawDecode(t *testing.T) {
	encoded := `{"type":"user","content":"\u0073\u006b-` + strings.Repeat("F", 100) + `needle_fixture_tail` + strings.Repeat("T", 150) + ` trailing note"}`
	s := Session{Tool: "claude", Path: transcriptFile(t, encoded)}
	for _, literal := range []bool{false, true} {
		q, err := compileSearch(SearchOpts{Pattern: "needle_fixture_tail", Literal: literal})
		if err != nil {
			t.Fatal(err)
		}
		safe, hits := searchOne(s, q, false, false)
		if hits == 0 || !strings.Contains(safe, redacted) || strings.Contains(safe, "needle_fixture_tail") || strings.Contains(safe, strings.Repeat("T", 6)) {
			t.Errorf("redacted snippet: %q (%d hits)", safe, hits)
		}
		open, hits := searchOne(s, q, false, true)
		if hits == 0 || !strings.Contains(open, "needle_fixture_tail") {
			t.Errorf("raw snippet: %q (%d hits)", open, hits)
		}
	}
}

func TestSearchRedactsEscapedJSONCredentialField(t *testing.T) {
	line := `{"password":"prefix-fixture\"tail-fixture!","content":"anchor"}`
	snippet := searchExcerpt(line, strings.Index(line, "anchor"), true, false)
	if strings.Contains(snippet, "fixture") || !strings.Contains(snippet, redacted) {
		t.Errorf("escaped credential leaked: %q", snippet)
	}
}

func TestSearchRedactsPreview(t *testing.T) {
	oldHome := store.Home
	store.Home = t.TempDir()
	t.Cleanup(func() { store.Home = oldHome })
	dir := "/project/preview"
	folder := filepath.Join(store.Home, ".claude", "projects", store.EncodeClaude(dir))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	const fake = "ghp_fixture_not_a_real_token123"
	path := filepath.Join(folder, "first.jsonl")
	text := textRecord("user", "preview "+fake) + "\n" + textRecord("assistant", "find this match") + "\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	opts := SearchOpts{Dir: dir, Pattern: "find this match"}
	rows, err := Search(opts)
	if err != nil || len(rows) != 1 || rows[0].Preview != "preview "+redacted {
		t.Fatalf("safe preview: %+v, %v", rows, err)
	}
	opts.Raw = true
	rows, err = Search(opts)
	if err != nil || len(rows) != 1 || rows[0].Preview != "preview "+fake {
		t.Fatalf("raw preview: %+v, %v", rows, err)
	}
}
