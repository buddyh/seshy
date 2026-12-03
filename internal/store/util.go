// Package store holds shared helpers for reading agent session stores.
package store

import (
	"bufio"
	"database/sql"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	_ "modernc.org/sqlite" // pure-Go sqlite driver
)

// Home returns the user's home directory (cached). SESHY_HOME overrides it,
// which lets demos and fixture-based tests point every agent store at a
// synthetic home (the Go twin of the wrapped package's SESHY_WRAPPED_HOME).
var Home = func() string {
	if h := os.Getenv("SESHY_HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}()

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// EncodeClaude maps an absolute path to Claude's project-folder name.
func EncodeClaude(abspath string) string {
	return nonAlnum.ReplaceAllString(abspath, "-")
}

var rolloutDecoders sync.Pool

type zstdFile struct {
	io.Reader
	file    *os.File
	decoder *zstd.Decoder
}

func (f *zstdFile) Close() error {
	if f.decoder != nil {
		_ = f.decoder.Reset(nil)
		rolloutDecoders.Put(f.decoder)
		f.decoder, f.Reader = nil, f.file
	}
	return f.file.Close()
}

// OpenMaybeZstd opens a file, decoding .jsonl.zst streams as they are read.
func OpenMaybeZstd(path string) (io.ReadCloser, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(path, ".jsonl.zst") {
		return f, nil
	}
	var decoder *zstd.Decoder
	if cached := rolloutDecoders.Get(); cached != nil {
		decoder = cached.(*zstd.Decoder)
		err = decoder.Reset(f)
	} else {
		// Callers already parallelize across files and often read one line.
		decoder, err = zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return &zstdFile{Reader: decoder, file: f, decoder: decoder}, nil
}

// CodexRolloutRoots returns the active and archived Codex transcript stores.
func CodexRolloutRoots(home string) []string {
	return []string{filepath.Join(home, ".codex", "sessions"), filepath.Join(home, ".codex", "archived_sessions")}
}

// WalkCodexRollouts visits plain and compressed rollouts in both stores.
func WalkCodexRollouts(home string, visit func(path string, info fs.FileInfo)) {
	for _, root := range CodexRolloutRoots(home) {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !strings.HasPrefix(d.Name(), "rollout-") ||
				!(strings.HasSuffix(d.Name(), ".jsonl") || strings.HasSuffix(d.Name(), ".jsonl.zst")) {
				return nil
			}
			if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
				visit(path, info)
			}
			return nil
		})
	}
}

// FirstLine returns the first line of a file.
func FirstLine(path string) (string, error) {
	f, err := OpenMaybeZstd(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\n"), nil
}

// Glob is a thin filepath.Glob wrapper that swallows the (always-nil) bad-pattern error.
func Glob(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	return m
}

// ScanResult pairs a path with its parsed-out values from a concurrent scan.
type ScanResult struct {
	Path  string
	First string
}

// ScanFirstLines reads the first line of every path concurrently (bounded).
func ScanFirstLines(paths []string, limit int) []ScanResult {
	if limit <= 0 {
		limit = 32
	}
	sem := make(chan struct{}, limit)
	out := make([]ScanResult, len(paths))
	var wg sync.WaitGroup
	for i, p := range paths {
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			first, _ := FirstLine(p)
			out[i] = ScanResult{Path: p, First: first}
		}(i, p)
	}
	wg.Wait()
	return out
}

// OpenRO opens a sqlite DB read-only (WAL-safe).
func OpenRO(path string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+path+"?mode=ro")
}

// TrimSlash trims a single trailing slash.
func TrimSlash(s string) string { return strings.TrimRight(s, "/") }
