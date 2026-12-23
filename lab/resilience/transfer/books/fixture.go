package books

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// VerifyTestdata checks that every entry in testdata/SHA256SUMS and testdata/MANIFEST.json
// matches the committed read-only files on disk.
func VerifyTestdata(testdataDir string) (*FixtureManifest, error) {
	sumsPath := filepath.Join(testdataDir, "SHA256SUMS")
	f, err := os.Open(sumsPath)
	if err != nil {
		return nil, fmt.Errorf("open testdata SHA256SUMS: %w", err)
	}
	defer f.Close()

	checked := 0
	scanner := bufio.NewScanner(f)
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
		relPath := fields[1]
		gotHex, _, err := sha256File(filepath.Join(testdataDir, filepath.FromSlash(relPath)))
		if err != nil {
			return nil, fmt.Errorf("hash %s: %w", relPath, err)
		}
		if gotHex != wantHex {
			return nil, fmt.Errorf("sha256 mismatch for %s: got %s want %s", relPath, gotHex, wantHex)
		}
		checked++
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan SHA256SUMS: %w", err)
	}
	if checked == 0 {
		return nil, fmt.Errorf("testdata SHA256SUMS had zero entries")
	}

	manifestBytes, err := os.ReadFile(filepath.Join(testdataDir, "MANIFEST.json"))
	if err != nil {
		return nil, fmt.Errorf("read testdata MANIFEST.json: %w", err)
	}
	var manifest FixtureManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, fmt.Errorf("parse testdata MANIFEST.json: %w", err)
	}
	for _, entry := range manifest.Files {
		gotHex, gotSize, err := sha256File(filepath.Join(testdataDir, filepath.FromSlash(entry.Path)))
		if err != nil {
			return nil, fmt.Errorf("manifest file %s: %w", entry.Path, err)
		}
		if gotHex != strings.ToLower(entry.SHA256) {
			return nil, fmt.Errorf("manifest sha256 mismatch for %s: got %s want %s", entry.Path, gotHex, entry.SHA256)
		}
		if gotSize != entry.Bytes {
			return nil, fmt.Errorf("manifest size mismatch for %s: got %d want %d", entry.Path, gotSize, entry.Bytes)
		}
	}
	return &manifest, nil
}

// LoadConnectQueries loads the real multi-book queries from testdata/connect/learn/test.json.
func LoadConnectQueries(testdataDir string) ([]ConnectQuery, error) {
	raw, err := os.ReadFile(filepath.Join(testdataDir, "connect", "learn", "test.json"))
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
	return queries, nil
}

func sha256File(path string) (string, int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), int64(len(data)), nil
}
