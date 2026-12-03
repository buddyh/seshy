package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/buddyh/seshy/internal/store"
)

// Match is a session whose content matched a search, with an excerpt.
type Match struct {
	Session
	Snippet string `json:"snippet"`
	score   float64
}

// SearchOpts configures a content search across sessions.
type SearchOpts struct {
	Window     TimeWindow
	Pattern    string
	Dir        string // "" = every directory on the machine
	Sub        bool
	Agent      string
	IgnoreCase bool // default term matching always ignores case
	Regex      bool
	Raw        bool
	Literal    bool
	Sort       string // "relevance" (default) or "recent"
	Limit      int    // 0 = all
}

// Search scans local session stores, returning at most one excerpt per session.
func Search(o SearchOpts) ([]Match, error) {
	q, err := compileSearch(o)
	if err != nil {
		return nil, err
	}
	switch o.Sort {
	case "", "recent", "relevance":
	default:
		return nil, fmt.Errorf("--sort must be relevance or recent")
	}
	recent := o.Sort == "recent"

	sessions := CollectFiltered(CollectOpts{Dir: o.Dir, Sub: o.Sub, Agent: o.Agent, Window: o.Window}, 0, false)
	now := time.Now()
	out := make([]Match, len(sessions))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 24)
	for i, s := range sessions {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			snippet, hits := searchOne(s, q, recent, o.Raw)
			if hits == 0 {
				return
			}
			score := math.Log2(1 + float64(hits))
			if s.Preview == "" && (!recent || o.Dir != "") {
				s.Preview = FirstJSONLUser(s.Path)
			}
			if s.Preview != "" && q.index([]byte(s.Preview)) >= 0 {
				score += 3
			}
			score += 2 * math.Exp2(-max(0, now.Sub(s.Mtime).Hours())/(14*24))
			if !o.Raw {
				s.Preview = redactText(s.Preview)
			}
			out[i] = Match{Session: s, Snippet: snippet, score: score}
		})
	}
	wg.Wait()

	var matches []Match
	for _, m := range out {
		if m.Tool != "" {
			matches = append(matches, m)
		}
	}
	sort.SliceStable(matches, func(a, b int) bool {
		if !recent && matches[a].score != matches[b].score {
			return matches[a].score > matches[b].score
		}
		return matches[a].Mtime.After(matches[b].Mtime)
	})
	if o.Limit > 0 && len(matches) > o.Limit {
		matches = matches[:o.Limit]
	}
	return matches, nil
}

func searchOne(s Session, q searchQuery, recent, raw bool) (string, int) {
	// SQLite-backed stores use the already-loaded title.
	matchTitle := func() (string, int) {
		if s.Preview != "" {
			if pos := q.index([]byte(s.Preview)); pos >= 0 {
				return searchExcerpt(s.Preview, pos, false, raw), 1
			}
		}
		return "", 0
	}
	if s.Tool == "gemini" || s.Tool == "agy" {
		if snippet, hits, ok := searchMessages(s, q, recent, raw); ok && hits > 0 {
			return snippet, hits
		}
		return matchTitle()
	}
	if s.Tool == "opencode" {
		return matchTitle()
	}
	f, err := store.OpenMaybeZstd(s.Path)
	if err != nil {
		return matchTitle()
	}
	defer f.Close()

	jsonl := strings.HasSuffix(s.Path, ".jsonl") || strings.HasSuffix(s.Path, ".jsonl.zst")
	conversationOnly := jsonl && q.regex == nil && !q.literal
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	var snippet string
	hits := 0
	for sc.Scan() {
		line := sc.Bytes()
		if conversationOnly && !q.couldMatchRecord(line) {
			continue
		}
		pos := -1
		var text string
		if conversationOnly {
			text = searchRecordText(line)
			if text == "" {
				continue
			}
			pos = q.index([]byte(text))
		} else {
			pos = q.index(line)
			if pos >= 0 && jsonl && hasSearchBoilerplate(line) {
				text = searchRecordText(line)
				if text == "" {
					continue
				}
				pos = q.index([]byte(text))
			}
		}
		if pos < 0 {
			continue
		}
		if hits == 0 {
			encoded := text == ""
			if encoded {
				text = string(line)
			}
			snippet = searchExcerpt(text, pos, encoded, raw)
		}
		hits++
		// Cap the hit-count bonus so repeated transcripts cannot dominate.
		if recent || hits == 12 {
			break
		}
	}
	if hits == 0 {
		return matchTitle()
	}
	return snippet, hits
}

func hasSearchBoilerplate(line []byte) bool {
	return bytes.Contains(line, []byte("available_skills")) ||
		bytes.Contains(line, []byte("system-reminder")) ||
		bytes.Contains(line, []byte("Global Codex Agent Guidelines"))
}

func searchRecordText(line []byte) string {
	var record map[string]any
	if json.Unmarshal(line, &record) != nil {
		return ""
	}
	_, text := conversationText(record)
	return text
}

// excerpt returns a cleaned 150-rune window around idx, a byte position.
func excerpt(line string, idx int) string {
	start := min(max(0, idx), len(line))
	for start > 0 && start < len(line) && !utf8.RuneStart(line[start]) {
		start--
	}
	end := start
	for i := 0; i < 50 && start > 0; i++ {
		_, width := utf8.DecodeLastRuneInString(line[:start])
		start -= width
	}
	for i := 0; i < 100 && end < len(line); i++ {
		_, width := utf8.DecodeRuneInString(line[end:])
		end += width
	}
	w := clean(line[start:end])
	if start > 0 {
		w = "…" + w
	}
	if end < len(line) {
		w += "…"
	}
	return w
}

// searchExcerpt redacts before clipping so partial credentials cannot escape.
func searchExcerpt(text string, pos int, encoded, raw bool) string {
	if encoded {
		if !raw {
			text, pos = redactRawFields(text, pos)
		}
		text, pos = decodeExcerpt(text, pos)
	}
	if !raw {
		text, pos = redactExcerpt(text, pos)
	}
	return excerpt(text, pos)
}

// clean flattens whitespace and removes control characters from an excerpt.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r < 0x20:
			return -1
		default:
			return r
		}
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// searchMessages matches conversation text for stores that are not plain
// line-oriented transcripts: Gemini CLI chat JSON and Antigravity
// transcript.jsonl. ok is false when the session has no readable transcript.
func searchMessages(s Session, q searchQuery, recent, raw bool) (snippet string, hits int, ok bool) {
	visit := func(m convMessage) bool {
		pos := q.index([]byte(m.Text))
		if pos < 0 {
			return true
		}
		if hits == 0 {
			snippet = searchExcerpt(m.Text, pos, false, raw)
		}
		hits++
		return !(recent || hits == 12)
	}
	err := eachConversationMessage(s, visit)
	return snippet, hits, err == nil
}

// eachConversationMessage streams the user and assistant messages of a
// Gemini CLI or Antigravity session until visit returns false.
func eachConversationMessage(s Session, visit func(convMessage) bool) error {
	switch s.Tool {
	case "gemini":
		c, ok := readGeminiChat(s.Path)
		if !ok {
			return fmt.Errorf("Gemini chat unreadable")
		}
		for _, m := range c.messages() {
			if !visit(m) {
				break
			}
		}
		return nil
	case "agy":
		p := agyTranscriptPath(s.ID)
		if p == "" {
			return fmt.Errorf("Antigravity transcript unavailable")
		}
		return agyTranscript(p, visit)
	}
	return fmt.Errorf("no conversation reader for %s", s.Tool)
}
