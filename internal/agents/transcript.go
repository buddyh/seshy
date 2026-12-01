package agents

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/buddyh/seshy/internal/store"
)

// TranscriptMessage is a user or assistant text message with a source location.
// Tools, reasoning, system instructions, and injected setup records are omitted.
type TranscriptMessage struct {
	Role       string `json:"role"`
	Text       string `json:"text"`
	Timestamp  string `json:"timestamp,omitempty"`
	ByteOffset *int64 `json:"byte_offset,omitempty"`
	MessageID  string `json:"message_id,omitempty"`
	Truncated  bool   `json:"truncated"`
	viewMatch  bool
}

// TranscriptPage reports exactly which part of the source was readable.
type TranscriptPage struct {
	Messages         []TranscriptMessage `json:"messages"`
	NextOffset       *int64              `json:"next_offset"`
	SourceBytes      int64               `json:"source_bytes"` // decoded size, 0 if not known yet
	ScannedBytes     int64               `json:"scanned_bytes"`
	SkippedRecords   int                 `json:"skipped_records"`
	MalformedRecords int                 `json:"malformed_records"`
	Complete         bool                `json:"complete"`
	Mode             string              `json:"mode"`
	Warnings         []string            `json:"warnings"`
}

// TranscriptOptions bounds source scanning and returned text independently.
type TranscriptOptions struct {
	Offset         int64
	Limit          int
	MaxChars       int
	MaxBytes       int64
	Tail           bool
	LiteralQuery   string
	formatViewText func(string) (text string, matched, truncated bool)
}

// ReadJSONLTranscript reads bounded conversation text from a selected transcript.
// Offset is a byte boundary returned by an earlier page, not a filesystem path.
func ReadJSONLTranscript(path string, o TranscriptOptions) (TranscriptPage, error) {
	p := TranscriptPage{Messages: []TranscriptMessage{}, Warnings: []string{}, Mode: "page"}
	if o.Limit < 1 || o.Limit > 100 || o.MaxChars < 256 || o.MaxChars > 64000 || o.MaxBytes < 1 || o.MaxBytes > 16<<20 || o.Offset < 0 {
		return p, fmt.Errorf("invalid transcript bounds")
	}
	if strings.HasSuffix(path, ".jsonl.zst") {
		return readCompressedTranscript(path, p, o)
	}
	f, err := os.Open(path)
	if err != nil {
		return p, fmt.Errorf("transcript unavailable: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return p, err
	}
	if !st.Mode().IsRegular() {
		return p, fmt.Errorf("transcript must be a regular file")
	}
	size := st.Size()
	start := o.Offset
	if o.Tail {
		start = max(0, size-o.MaxBytes)
	}
	if start > size {
		return p, fmt.Errorf("offset exceeds source size; refresh the session")
	}
	return readTranscriptPage(io.NewSectionReader(f, 0, size), p, o, start, size)
}

// readCompressedTranscript uses decoded byte offsets. Forward pages decode only
// as far as needed; seeking to the tail requires counting the decoded stream.
func readCompressedTranscript(path string, p TranscriptPage, o TranscriptOptions) (TranscriptPage, error) {
	st, err := os.Stat(path)
	if err != nil {
		return p, fmt.Errorf("transcript unavailable: %w", err)
	}
	if !st.Mode().IsRegular() {
		return p, fmt.Errorf("transcript must be a regular file")
	}
	size, start := int64(-1), o.Offset
	if o.Tail {
		f, err := store.OpenMaybeZstd(path)
		if err != nil {
			return p, err
		}
		size, err = io.Copy(io.Discard, f)
		f.Close()
		if err != nil {
			return p, err
		}
		start = max(0, size-o.MaxBytes)
	}
	f, err := store.OpenMaybeZstd(path)
	if err != nil {
		return p, err
	}
	defer f.Close()
	return readTranscriptPage(f, p, o, start, size)
}

func readTranscriptPage(source io.Reader, p TranscriptPage, o TranscriptOptions, start, size int64) (TranscriptPage, error) {
	if size >= 0 {
		p.SourceBytes = size
	}
	if o.Tail {
		p.Mode = "recent"
	}
	atBoundary := true
	if start > 0 {
		var before [1]byte
		if seeker, ok := source.(io.Seeker); ok {
			if _, err := seeker.Seek(start-1, io.SeekStart); err != nil {
				return p, err
			}
		} else if _, err := io.CopyN(io.Discard, source, start-1); err != nil {
			return p, fmt.Errorf("offset exceeds decoded source size: %w", err)
		}
		if _, err := io.ReadFull(source, before[:]); err != nil {
			return p, fmt.Errorf("invalid source offset: %w", err)
		}
		atBoundary = before[0] == '\n'
		if !atBoundary && !o.Tail {
			return p, fmt.Errorf("offset must be a returned record boundary")
		}
	}
	underlying := bufio.NewReader(source)
	budget := &io.LimitedReader{R: underlying, N: o.MaxBytes}
	r := bufio.NewReader(budget)
	moreBytes := func(pos int64) (bool, error) {
		if size >= 0 {
			return pos < size, nil
		}
		probe := r
		if r.Buffered() == 0 && budget.N == 0 {
			probe = underlying
		}
		if _, err := probe.Peek(1); err != nil {
			if err == io.EOF {
				p.SourceBytes = pos
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	pos := start
	if !atBoundary {
		b, _ := r.ReadBytes('\n')
		pos += int64(len(b))
		p.ScannedBytes += int64(len(b))
	}
	chars := 0
	for {
		at := pos
		b, readErr := r.ReadBytes('\n')
		pos += int64(len(b))
		p.ScannedBytes += int64(len(b))
		if len(b) == 0 {
			if readErr != nil && readErr != io.EOF {
				return p, readErr
			}
			break
		}
		if readErr == io.EOF && b[len(b)-1] != '\n' {
			more, err := moreBytes(pos)
			if err != nil {
				return p, err
			}
			if more {
				if at == start {
					return p, fmt.Errorf("source record exceeds scan budget; cannot safely continue")
				}
				p.Warnings = appendOnce(p.Warnings, "Source scan budget ended inside a record; continue with next_offset.")
				p.NextOffset = &at
				break
			}
		}
		if len(b) > 1<<20 {
			p.MalformedRecords++
			p.Warnings = appendOnce(p.Warnings, "A source record exceeded the 1 MiB record limit.")
		} else {
			var d map[string]any
			if json.Unmarshal(b, &d) != nil {
				if strings.TrimSpace(string(b)) != "" {
					p.MalformedRecords++
				}
			} else if role, text := conversationText(d); text != "" {
				if o.LiteralQuery != "" {
					matched, found := LiteralExcerpt(text, o.LiteralQuery)
					if !found {
						p.SkippedRecords++
						if readErr == io.EOF {
							break
						}
						continue
					}
					text = matched
				}
				available := o.MaxChars - chars
				if o.Tail {
					available = min(o.MaxChars, 6000)
				}
				if available <= 0 {
					p.NextOffset = &at
					break
				}
				runes := []rune(text)
				m := TranscriptMessage{Role: role, Text: text, ByteOffset: &at, Truncated: len(runes) > available, Timestamp: messageTimestamp(d)}
				if m.Truncated {
					m.Text = string(runes[:available])
					p.Warnings = appendOnce(p.Warnings, "Message text was clipped to the output budget.")
				}
				p.Messages = append(p.Messages, m)
				chars += len([]rune(m.Text))
				if o.Tail {
					for len(p.Messages) > o.Limit || chars > o.MaxChars {
						chars -= len([]rune(p.Messages[0].Text))
						p.Messages = p.Messages[1:]
						p.Warnings = appendOnce(p.Warnings, "Recent view omits earlier messages to fit the output budget.")
					}
				} else if len(p.Messages) >= o.Limit || chars >= o.MaxChars {
					break
				}
			} else {
				p.SkippedRecords++
				if d["type"] == "compacted" {
					p.Warnings = appendOnce(p.Warnings, "Source includes a compaction marker; earlier conversation coverage may be incomplete.")
				}
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return p, readErr
			}
			break
		}
	}
	more, err := moreBytes(pos)
	if err != nil {
		return p, err
	}
	if !o.Tail && p.NextOffset == nil && more {
		p.NextOffset = &pos
	}
	p.Complete = start == 0 && !more && p.NextOffset == nil && p.MalformedRecords == 0 && len(p.Warnings) == 0
	if o.Tail && start > 0 {
		p.Warnings = appendOnce(p.Warnings, "Recent view omits earlier source records.")
	}
	if p.MalformedRecords > 0 {
		p.Warnings = appendOnce(p.Warnings, "Malformed or oversized source records were skipped.")
	}
	return p, nil
}

// LiteralExcerpt returns a case-insensitive match surrounded by source text.
// Rune positions preserve valid UTF-8 even when lowercasing changes byte lengths.
func LiteralExcerpt(text, query string) (string, bool) {
	if query == "" {
		return "", false
	}
	lower := strings.ToLower(text)
	at := strings.Index(lower, strings.ToLower(query))
	if at < 0 {
		return "", false
	}
	position := utf8.RuneCountInString(lower[:at])
	runes := []rune(text)
	return string(runes[max(0, position-100):min(len(runes), position+utf8.RuneCountInString(query)+300)]), true
}

var conversationBoilerplate = regexp.MustCompile(`(?s)<available_skills(?:\s[^>]*)?>.*?(?:</available_skills>|$)|<system-reminder(?:\s[^>]*)?>.*?(?:</system-reminder>|$)`)

func conversationText(d map[string]any) (string, string) {
	// Codex's event stream duplicates response_item messages. Only use the
	// canonical message records, not event_msg/user_message/agent_message.
	if t, _ := d["type"].(string); t == "event_msg" || t == "compacted" {
		return "", ""
	}
	if d["channel"] == "analysis" {
		return "", ""
	}
	if p, ok := d["payload"].(map[string]any); ok {
		if p["channel"] == "analysis" {
			return "", ""
		}
	}
	role, text := extractMsg(d)
	if role != "user" && role != "assistant" {
		return "", ""
	}
	if strings.Contains(text, "<available_skills") || strings.Contains(text, "<system-reminder") {
		text = conversationBoilerplate.ReplaceAllString(text, " ")
	}
	text = strings.TrimSpace(text)
	if text == "" || isNoise(text) || strings.Contains(text[:min(160, len(text))], "Global Codex Agent Guidelines") {
		return "", ""
	}
	for _, prefix := range previewSkip {
		if strings.HasPrefix(text, prefix) {
			return "", ""
		}
	}
	return role, text
}

func messageTimestamp(d map[string]any) string {
	if s, _ := d["timestamp"].(string); s != "" {
		return s
	}
	if m, ok := d["message"].(map[string]any); ok {
		if s, _ := m["timestamp"].(string); s != "" {
			return s
		}
	}
	return ""
}

func appendOnce(ss []string, s string) []string {
	for _, v := range ss {
		if v == s {
			return ss
		}
	}
	return append(ss, s)
}
