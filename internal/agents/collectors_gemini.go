package agents

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/buddyh/seshy/internal/store"
)

// collectGemini reads Gemini CLI chats: ~/.gemini/tmp/<project>/chats/session-*.json.
// <project> is either a project slug or the sha256 of the working directory.
func collectGemini(target string, sub, global bool, window TimeWindow) []Session {
	root := filepath.Join(store.Home, ".gemini", "tmp")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	target = store.TrimSlash(target)
	known := geminiKnownProjects()
	var out []Session
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		cwd := geminiProjectDir(filepath.Join(root, e.Name()), e.Name(), known)
		files, _ := filepath.Glob(filepath.Join(root, e.Name(), "chats", "session-*.json"))
		for _, p := range files {
			fi, err := os.Stat(p)
			if err != nil || !window.Contains(fi.ModTime()) {
				continue
			}
			c, ok := readGeminiChat(p)
			if !ok || c.SessionID == "" || c.Kind == "subagent" {
				continue
			}
			s := Session{
				Tool: "gemini", ID: c.SessionID, Path: p, Dir: cwd, Mtime: fi.ModTime(),
				preFilled: true,
			}
			for _, m := range c.messages() {
				if s.Preview == "" && m.Role == "user" {
					s.Preview = firstLine(m.Text)
				}
				if s.Model == "" && m.model != "" {
					s.Model = m.model
				}
				s.Msgs++
			}
			out = append(out, s)
		}
	}
	// Gemini keeps copies of one chat under both slug and hash folders.
	// Deduplicate before scoping so a copy with a known directory can win.
	out = dedupGemini(out)
	if global {
		return out
	}
	return slices.DeleteFunc(out, func(s Session) bool {
		return s.Dir == "" || (s.Dir != target && !(sub && strings.HasPrefix(s.Dir, target+"/")))
	})
}

// dedupGemini keeps one row per session ID: the one with a known directory,
// then the most recently modified.
func dedupGemini(rows []Session) []Session {
	best := map[string]int{}
	var out []Session
	for _, s := range rows {
		i, seen := best[s.ID]
		if !seen {
			best[s.ID] = len(out)
			out = append(out, s)
			continue
		}
		cur := out[i]
		if (cur.Dir == "" && s.Dir != "") || ((cur.Dir == "") == (s.Dir == "") && s.Mtime.After(cur.Mtime)) {
			out[i] = s
		}
	}
	return out
}

// geminiKnownProjects maps sha256(cwd) -> cwd and slug -> cwd from projects.json.
func geminiKnownProjects() map[string]string {
	known := map[string]string{}
	b, err := os.ReadFile(filepath.Join(store.Home, ".gemini", "projects.json"))
	if err != nil {
		return known
	}
	var doc struct {
		Projects map[string]string `json:"projects"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return known
	}
	for cwd, slug := range doc.Projects {
		cwd = store.TrimSlash(cwd)
		sum := sha256.Sum256([]byte(cwd))
		known[hex.EncodeToString(sum[:])] = cwd
		if slug != "" {
			known[slug] = cwd
		}
	}
	return known
}

func geminiProjectDir(dir, name string, known map[string]string) string {
	if b, err := os.ReadFile(filepath.Join(dir, ".project_root")); err == nil {
		if p := strings.TrimSpace(string(b)); p != "" {
			return store.TrimSlash(p)
		}
	}
	return known[name]
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

type geminiChat struct {
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	Messages  []struct {
		Type    string          `json:"type"`
		Content json.RawMessage `json:"content"`
		Model   string          `json:"model"`
	} `json:"messages"`
}

type convMessage struct {
	Role, Text string
	model      string
}

func readGeminiChat(path string) (geminiChat, bool) {
	var c geminiChat
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return c, false
	}
	return c, true
}

// messages returns the user and assistant text of a chat; info and error
// records are skipped. Content is a string or a list of {"text": ...} parts.
func (c geminiChat) messages() []convMessage {
	var out []convMessage
	for _, m := range c.Messages {
		role := map[string]string{"user": "user", "gemini": "assistant"}[m.Type]
		if role == "" {
			continue
		}
		var text string
		if json.Unmarshal(m.Content, &text) != nil {
			var parts []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(m.Content, &parts) != nil {
				continue
			}
			var sb strings.Builder
			for _, p := range parts {
				sb.WriteString(p.Text)
			}
			text = sb.String()
		}
		if text = strings.TrimSpace(text); text != "" {
			out = append(out, convMessage{Role: role, Text: text, model: m.Model})
		}
	}
	return out
}

// agyBrainRoots are the Antigravity stores that keep per-conversation
// artifacts: the CLI, the IDE, and the IDE's data directory.
func agyBrainRoots() []string {
	g := filepath.Join(store.Home, ".gemini")
	return []string{
		filepath.Join(g, "antigravity-cli", "brain"),
		filepath.Join(g, "antigravity", "brain"),
		filepath.Join(g, "antigravity-ide", "brain"),
	}
}

func agyTranscriptPath(id string) string {
	if id == "" || strings.ContainsAny(id, `/\`) {
		return ""
	}
	for _, r := range agyBrainRoots() {
		p := filepath.Join(r, id, ".system_generated", "logs", "transcript.jsonl")
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// agyTranscript streams the user and assistant text of an Antigravity
// transcript.jsonl. Tool steps and empty planner steps are skipped.
func agyTranscript(path string, visit func(convMessage) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var r struct {
			Type    string `json:"type"`
			Content string `json:"content"`
		}
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			continue
		}
		var m convMessage
		switch r.Type {
		case "USER_INPUT":
			m = convMessage{Role: "user", Text: agyUserText(r.Content)}
		case "PLANNER_RESPONSE":
			m = convMessage{Role: "assistant", Text: strings.TrimSpace(r.Content)}
		}
		if m.Text != "" && !visit(m) {
			return nil
		}
	}
	return sc.Err()
}

// agyUserText returns the request inside <USER_REQUEST>, dropping the
// metadata blocks Antigravity appends to every user step.
func agyUserText(s string) string {
	if i := strings.Index(s, "<USER_REQUEST>"); i >= 0 {
		s = s[i+len("<USER_REQUEST>"):]
		if j := strings.Index(s, "</USER_REQUEST>"); j >= 0 {
			s = s[:j]
		}
	}
	return strings.TrimSpace(s)
}

// agyBrainSessions lists conversations that have a transcript.jsonl but are
// not already known from the CLI's last-conversation map.
func agyBrainSessions(seen map[string]bool, dirOf map[string]string, target string, sub, global bool) []Session {
	var out []Session
	for _, root := range agyBrainRoots() {
		ents, _ := os.ReadDir(root)
		for _, e := range ents {
			id := e.Name()
			if !e.IsDir() || seen[id] {
				continue
			}
			p := filepath.Join(root, id, ".system_generated", "logs", "transcript.jsonl")
			fi, err := os.Stat(p)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			cwd := dirOf[id]
			if !global && (cwd == "" || (cwd != target && !(sub && strings.HasPrefix(cwd, target+"/")))) {
				continue
			}
			seen[id] = true
			s := Session{Tool: "agy", ID: id, Path: p, Dir: cwd, Mtime: fi.ModTime(), preFilled: true}
			agyTranscript(p, func(m convMessage) bool {
				if m.Role == "user" {
					s.Preview = firstLine(m.Text)
					return false
				}
				return true
			})
			out = append(out, s)
		}
	}
	return out
}
