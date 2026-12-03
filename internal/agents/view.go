package agents

import (
	"bufio"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/buddyh/seshy/internal/store"
)

// ViewOpts selects the session and the number of messages around the anchor.
type ViewOpts struct {
	ID, Around string
	Context    int
	Scope      CollectOpts
	Raw        bool
}

// ViewMessage is a conversational turn in the selected window.
type ViewMessage struct {
	Role      string `json:"role"`
	Text      string `json:"text"`
	Match     bool   `json:"match,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// SessionView is the conversation window and its source session.
type SessionView struct {
	Session  Session       `json:"session"`
	Messages []ViewMessage `json:"messages"`
}

// View returns chronological messages around the first matching turn, or
// the most recent turn and its preceding context when no query is supplied.
func View(o ViewOpts) (SessionView, error) {
	var result SessionView
	if o.Context < 0 || o.Context > 50 {
		return result, fmt.Errorf("--context must be between 0 and 50")
	}
	var query *searchQuery
	if o.Around != "" {
		q, err := compileSearch(SearchOpts{Pattern: o.Around})
		if err != nil {
			return result, err
		}
		query = &q
	}
	session, err := resolveViewSession(o.ID, o.Scope)
	if err != nil {
		return result, err
	}
	result.Session = session
	history := o.Context + 1
	if o.Around != "" {
		history = o.Context
	}
	var found bool
	following := 0
	err = scanViewMessages(session, o.Raw, query, func(m ViewMessage) bool {
		if found {
			m.Match = false
			result.Messages = append(result.Messages, m)
			following++
			return following < o.Context
		}
		if m.Match {
			found = true
			result.Messages = append(result.Messages, m)
			return o.Context > 0
		}
		if history > 0 {
			if len(result.Messages) == history {
				copy(result.Messages, result.Messages[1:])
				result.Messages = result.Messages[:history-1]
			}
			result.Messages = append(result.Messages, m)
		}
		return true
	})
	if err != nil {
		return SessionView{}, err
	}
	if o.Around != "" && !found {
		return SessionView{}, fmt.Errorf("no matching conversation turn in session %s", session.ID)
	}
	if len(result.Messages) == 0 {
		return SessionView{}, fmt.Errorf("session %s has no readable conversation turns", session.ID)
	}
	if !o.Raw {
		result.Session.Preview = redactText(result.Session.Preview)
		for i := range result.Messages {
			result.Messages[i].Text = redactText(result.Messages[i].Text)
		}
	}
	return result, nil
}

func resolveViewSession(id string, scope CollectOpts) (Session, error) {
	if agent, native, ok := strings.Cut(id, ":"); ok {
		if _, known := Metas[agent]; known {
			if scope.Agent != "" && scope.Agent != agent {
				return Session{}, fmt.Errorf("session ID and --agent select different agents")
			}
			scope.Agent, id = agent, native
		}
	}
	if id == "" {
		return Session{}, fmt.Errorf("session ID must contain text")
	}
	var exact, prefix []Session
	seen := make(map[[2]string]bool)
	for _, session := range CollectFiltered(scope, 0, false) {
		if !strings.HasPrefix(session.ID, id) {
			continue
		}
		key := [2]string{session.Tool, session.ID}
		if seen[key] {
			continue // alternate copies of the same native session
		}
		seen[key] = true
		if session.ID == id {
			exact = append(exact, session)
		} else {
			prefix = append(prefix, session)
		}
	}
	if len(exact) != 0 {
		prefix = exact
	}
	switch len(prefix) {
	case 0:
		return Session{}, fmt.Errorf("no session matches %q", id)
	case 1:
		return prefix[0], nil
	default:
		return Session{}, fmt.Errorf("session ID %q is ambiguous; use the full ID or --agent", id)
	}
}

func scanViewMessages(s Session, raw bool, query *searchQuery, visit func(ViewMessage) bool) error {
	path := s.Path
	switch s.Tool {
	case "grok":
		path = filepath.Join(filepath.Dir(path), "chat_history.jsonl")
	case "agy", "gemini":
		return eachConversationMessage(s, func(m convMessage) bool {
			return visit(ViewMessage{Role: m.Role, Text: m.Text, Match: query != nil && query.index([]byte(m.Text)) >= 0})
		})
	case "opencode":
		return scanOpenCodeView(s, raw, query, visit)
	}
	f, err := store.OpenMaybeZstd(path)
	if err != nil {
		return fmt.Errorf("session transcript unavailable: %w", err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var record map[string]any
		if json.Unmarshal(scanner.Bytes(), &record) != nil {
			continue
		}
		role, text := conversationText(record)
		if text != "" && !visit(ViewMessage{Role: role, Text: text, Match: query != nil && query.index([]byte(text)) >= 0}) {
			return nil
		}
	}
	return scanner.Err()
}

func scanOpenCodeView(s Session, raw bool, query *searchQuery, visit func(ViewMessage) bool) error {
	o := TranscriptOptions{Limit: 32, MaxChars: 64000, MaxBytes: 16 << 20}
	o.formatViewText = func(text string) (string, bool, bool) {
		pos := -1
		if query != nil {
			pos = query.index([]byte(text))
		}
		if !raw {
			text, pos = redactExcerpt(text, pos)
		}
		// Keep a full page within the transcript reader's character budget.
		const maxTurnChars = 1800
		if utf8.RuneCountInString(text) <= maxTurnChars {
			return text, pos >= 0, false
		}
		if pos >= 0 {
			return excerpt(text, pos), true, true
		}
		return string([]rune(text)[:maxTurnChars-1]) + "…", false, true
	}
	for {
		page, err := ReadOpenCodeTranscript(s, o)
		if err != nil {
			return err
		}
		for _, message := range page.Messages {
			if !visit(ViewMessage{Role: message.Role, Text: message.Text, Match: message.viewMatch, Truncated: message.Truncated}) {
				return nil
			}
		}
		if page.NextOffset == nil {
			return nil
		}
		if *page.NextOffset <= o.Offset {
			return fmt.Errorf("could not continue reading the OpenCode transcript")
		}
		o.Offset = *page.NextOffset
	}
}
