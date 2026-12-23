package books

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxFixtureSumsBytes = 1 << 20  // 1 MiB
	maxFixtureFileBytes = 16 << 20 // 16 MiB
)

// FixtureManifest mirrors testdata/MANIFEST.json.
type FixtureManifest struct {
	Schema     string             `json:"schema"`
	SourceRepo string             `json:"source_repo"`
	SourceRev  string             `json:"source_rev"`
	Files      []FixtureFileEntry `json:"files"`
}

// FixtureFileEntry describes one verified file in testdata/MANIFEST.json.
type FixtureFileEntry struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// ConnectQuery represents a real multi-book query from testdata/connect/learn/test.json.
type ConnectQuery struct {
	ID    string        `json:"id"`
	Ask   string        `json:"ask"`
	Rule  string        `json:"rule"` // "min" or "max"
	Parts []ConnectPart `json:"parts"`
}

// ConnectPart is one book-grounded fact participating in a ConnectQuery.
type ConnectPart struct {
	Book  int    `json:"book"`
	Clue  string `json:"clue"`
	Value int    `json:"value"`
	Quote string `json:"quote"`
}

// Validate ensures a ConnectQuery has a non-empty ID, at least one part, and a supported rule.
func (q ConnectQuery) Validate() error {
	if strings.TrimSpace(q.ID) == "" {
		return fmt.Errorf("connect query has empty id")
	}
	if len(q.Parts) == 0 {
		return fmt.Errorf("connect query %q has no parts", q.ID)
	}
	if q.Rule != "min" && q.Rule != "max" {
		return fmt.Errorf("connect query %q has invalid rule %q (want min or max)", q.ID, q.Rule)
	}
	return nil
}

// VerifyTestdata checks that every entry in testdata/SHA256SUMS and testdata/MANIFEST.json
// matches the committed read-only files on disk.
func VerifyTestdata(testdataDir string) (*FixtureManifest, error) {
	if strings.TrimSpace(testdataDir) == "" {
		return nil, fmt.Errorf("empty testdata directory")
	}
	root, err := os.OpenRoot(testdataDir)
	if err != nil {
		return nil, fmt.Errorf("open testdata root %q: %w", testdataDir, err)
	}
	defer root.Close()

	sumsRaw, err := readRootFile(root, "SHA256SUMS", maxFixtureSumsBytes)
	if err != nil {
		return nil, fmt.Errorf("read testdata SHA256SUMS: %w", err)
	}

	sumsByPath := make(map[string]string)
	scanner := bufio.NewScanner(bytes.NewReader(sumsRaw))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("malformed SHA256SUMS line: %q", line)
		}
		wantHex := strings.ToLower(fields[0])
		if !isValidSHA256Hex(wantHex) {
			return nil, fmt.Errorf("invalid sha256 digest in SHA256SUMS: %q", fields[0])
		}
		relPath, err := cleanFixtureRelPath(fields[1])
		if err != nil {
			return nil, fmt.Errorf("invalid path in SHA256SUMS: %w", err)
		}
		if _, dup := sumsByPath[relPath]; dup {
			return nil, fmt.Errorf("duplicate SHA256SUMS entry %q", relPath)
		}
		raw, err := readRootFile(root, relPath, maxFixtureFileBytes)
		if err != nil {
			return nil, fmt.Errorf("hash %s: %w", relPath, err)
		}
		gotHex := sha256Hex(raw)
		if gotHex != wantHex {
			return nil, fmt.Errorf("sha256 mismatch for %s: got %s want %s", relPath, gotHex, wantHex)
		}
		sumsByPath[relPath] = wantHex
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan SHA256SUMS: %w", err)
	}
	if len(sumsByPath) == 0 {
		return nil, fmt.Errorf("testdata SHA256SUMS had zero entries")
	}

	wantManifestHex, ok := sumsByPath["MANIFEST.json"]
	if !ok {
		return nil, fmt.Errorf("testdata SHA256SUMS missing MANIFEST.json entry")
	}
	manifestBytes, err := readRootFile(root, "MANIFEST.json", maxFixtureSumsBytes)
	if err != nil {
		return nil, fmt.Errorf("read testdata MANIFEST.json: %w", err)
	}
	if gotManifestHex := sha256Hex(manifestBytes); gotManifestHex != wantManifestHex {
		return nil, fmt.Errorf("MANIFEST.json sha256 mismatch: got %s want %s", gotManifestHex, wantManifestHex)
	}

	var manifest FixtureManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("parse testdata MANIFEST.json: %w", err)
	}
	if len(manifest.Files) == 0 {
		return nil, fmt.Errorf("testdata MANIFEST.json has no files")
	}
	seenManifest := make(map[string]struct{}, len(manifest.Files))
	for _, entry := range manifest.Files {
		relPath, err := cleanFixtureRelPath(entry.Path)
		if err != nil {
			return nil, fmt.Errorf("invalid manifest path %q: %w", entry.Path, err)
		}
		if _, dup := seenManifest[relPath]; dup {
			return nil, fmt.Errorf("duplicate manifest entry %q", relPath)
		}
		seenManifest[relPath] = struct{}{}

		wantHex := strings.ToLower(entry.SHA256)
		if !isValidSHA256Hex(wantHex) {
			return nil, fmt.Errorf("invalid manifest sha256 for %s: %q", relPath, entry.SHA256)
		}
		sumHex, inSums := sumsByPath[relPath]
		if !inSums {
			return nil, fmt.Errorf("manifest file %s missing from SHA256SUMS", relPath)
		}
		if sumHex != wantHex {
			return nil, fmt.Errorf("SHA256SUMS digest %s != manifest digest %s for %s", sumHex, wantHex, relPath)
		}
		raw, err := readRootFile(root, relPath, maxFixtureFileBytes)
		if err != nil {
			return nil, fmt.Errorf("manifest file %s: %w", relPath, err)
		}
		gotHex := sha256Hex(raw)
		if gotHex != wantHex {
			return nil, fmt.Errorf("manifest sha256 mismatch for %s: got %s want %s", relPath, gotHex, wantHex)
		}
		if int64(len(raw)) != entry.Bytes {
			return nil, fmt.Errorf("manifest size mismatch for %s: got %d want %d", relPath, len(raw), entry.Bytes)
		}
	}
	return &manifest, nil
}

// LoadConnectQueries loads the real multi-book queries from testdata/connect/learn/test.json.
func LoadConnectQueries(testdataDir string) ([]ConnectQuery, error) {
	if strings.TrimSpace(testdataDir) == "" {
		return nil, fmt.Errorf("empty testdata directory")
	}
	root, err := os.OpenRoot(testdataDir)
	if err != nil {
		return nil, fmt.Errorf("open testdata root %q: %w", testdataDir, err)
	}
	defer root.Close()

	raw, err := readRootFile(root, "connect/learn/test.json", maxFixtureFileBytes)
	if err != nil {
		return nil, fmt.Errorf("read connect/learn/test.json: %w", err)
	}
	var queries []ConnectQuery
	if err := json.Unmarshal(raw, &queries); err != nil {
		return nil, fmt.Errorf("parse connect/learn/test.json: %w", err)
	}
	if len(queries) == 0 {
		return nil, fmt.Errorf("connect/learn/test.json contains no queries")
	}
	for i, q := range queries {
		if err := q.Validate(); err != nil {
			return nil, fmt.Errorf("connect/learn/test.json[%d]: %w", i, err)
		}
	}
	return queries, nil
}

func cleanFixtureRelPath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", fmt.Errorf("empty relative path")
	}
	slashed := filepath.ToSlash(p)
	if strings.HasPrefix(slashed, "/") {
		return "", fmt.Errorf("absolute path %q not allowed", p)
	}
	clean := path.Clean(slashed)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != slashed {
		return "", fmt.Errorf("path traversal or non-canonical path %q", p)
	}
	return clean, nil
}

func readRootFile(root *os.Root, relPath string, limit int64) ([]byte, error) {
	info, err := root.Lstat(relPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", relPath)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s size %d exceeds %d bytes", relPath, info.Size(), limit)
	}
	f, err := root.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", relPath, limit)
	}
	return raw, nil
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sha256File(path string) (string, int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	return sha256Hex(data), int64(len(data)), nil
}
