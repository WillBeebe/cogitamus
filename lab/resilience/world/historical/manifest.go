// Package historical provides an offline parser, integrity verifier, and
// contract reconstructor over the pinned camera/scene historical archive under
// lab/resilience/world/historical/testdata.
//
// This package makes zero model calls, performs zero network I/O, never
// mutates testdata, and imports only the Go standard library plus
// lab/resilience/spec and lab/resilience/fari.
package historical

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// DefaultTestdataDir is the package-relative path to the checked-in historical archive.
	DefaultTestdataDir = "testdata"

	maxJSONFileBytes   = 2 * 1024 * 1024
	maxBinaryFileBytes = 2 * 1024 * 1024
	maxSumsFileBytes   = 256 * 1024
)

var (
	// ErrInvalidArchive indicates malformed or inconsistent historical fixture/manifest data.
	ErrInvalidArchive = errors.New("historical: invalid archive")

	// ErrChecksumMismatch indicates a SHA-256 or byte-size mismatch against MANIFEST.json or SHA256SUMS.
	ErrChecksumMismatch = errors.New("historical: checksum mismatch")
)

// SourceMetadata records a pinned upstream repository revision inside MANIFEST.json.
type SourceMetadata struct {
	Rev    string `json:"rev"`
	Prefix string `json:"prefix"`
}

// ManifestFile describes one pinned file inside MANIFEST.json.
type ManifestFile struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	SHA256     string `json:"sha256"`
	SourceRepo string `json:"source_repo"`
	SourcePath string `json:"source_path"`
}

// HistoricalManifest models lab/resilience/world/historical/testdata/MANIFEST.json.
type HistoricalManifest struct {
	Schema    string                    `json:"schema"`
	Sources   map[string]SourceMetadata `json:"sources"`
	FileCount int                       `json:"file_count"`
	Files     []ManifestFile            `json:"files"`
}

// ChecksumEntry holds one parsed line from testdata/SHA256SUMS.
type ChecksumEntry struct {
	SHA256 string
	Path   string
}

// ManifestVerification summarizes verified manifest and file checksum metadata.
type ManifestVerification struct {
	Manifest       HistoricalManifest
	Checksums      []ChecksumEntry
	ManifestSHA256 string
	VerifiedFiles  int
}

// VerifyTestdata verifies testdataRoot/MANIFEST.json via spec.VerifyHistoricalManifestBytes,
// parses testdataRoot/SHA256SUMS, checks every pinned file's size and SHA-256 digest,
// and ensures no unlisted regular files or symlinks exist under testdataRoot.
func VerifyTestdata(testdataRoot string) (*ManifestVerification, error) {
	if strings.TrimSpace(testdataRoot) == "" {
		return nil, fmt.Errorf("%w: empty testdata root", ErrInvalidArchive)
	}
	root, err := os.OpenRoot(testdataRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: open testdata root %q: %w", ErrInvalidArchive, testdataRoot, err)
	}
	defer root.Close()

	manifestRaw, err := readRootFile(root, "MANIFEST.json", maxJSONFileBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: read MANIFEST.json: %w", ErrInvalidArchive, err)
	}
	if err := spec.VerifyHistoricalManifestBytes(manifestRaw); err != nil {
		return nil, err
	}

	var manifest HistoricalManifest
	if err := decodeStrictJSON(manifestRaw, &manifest); err != nil {
		return nil, fmt.Errorf("%w: decode MANIFEST.json: %w", ErrInvalidArchive, err)
	}
	if len(manifest.Files) != manifest.FileCount || manifest.FileCount != spec.HistoricalFileCount {
		return nil, fmt.Errorf("%w: manifest file count %d/%d != %d", ErrInvalidArchive, len(manifest.Files), manifest.FileCount, spec.HistoricalFileCount)
	}

	sumsRaw, err := readRootFile(root, "SHA256SUMS", maxSumsFileBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: read SHA256SUMS: %w", ErrInvalidArchive, err)
	}
	checksums, err := parseSHA256SUMS(sumsRaw)
	if err != nil {
		return nil, err
	}
	if len(checksums) != manifest.FileCount {
		return nil, fmt.Errorf("%w: SHA256SUMS count %d != manifest file_count %d", ErrChecksumMismatch, len(checksums), manifest.FileCount)
	}

	sumsByPath := make(map[string]string, len(checksums))
	for _, entry := range checksums {
		if _, dup := sumsByPath[entry.Path]; dup {
			return nil, fmt.Errorf("%w: duplicate SHA256SUMS entry %q", ErrChecksumMismatch, entry.Path)
		}
		sumsByPath[entry.Path] = entry.SHA256
	}

	manifestByPath := make(map[string]ManifestFile, len(manifest.Files))
	for _, mf := range manifest.Files {
		clean := path.Clean(mf.Path)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != mf.Path {
			return nil, fmt.Errorf("%w: invalid manifest path %q", ErrInvalidArchive, mf.Path)
		}
		if !spec.IsValidSHA256(mf.SHA256) {
			return nil, fmt.Errorf("%w: invalid manifest sha256 for %q", ErrChecksumMismatch, mf.Path)
		}
		if _, dup := manifestByPath[mf.Path]; dup {
			return nil, fmt.Errorf("%w: duplicate manifest entry %q", ErrInvalidArchive, mf.Path)
		}
		sumSHA, ok := sumsByPath[mf.Path]
		if !ok {
			return nil, fmt.Errorf("%w: %q missing from SHA256SUMS", ErrChecksumMismatch, mf.Path)
		}
		if sumSHA != mf.SHA256 {
			return nil, fmt.Errorf("%w: SHA256SUMS digest %s != MANIFEST digest %s for %q", ErrChecksumMismatch, sumSHA, mf.SHA256, mf.Path)
		}
		manifestByPath[mf.Path] = mf
	}

	// Verify actual files on disk match MANIFEST.json and no extra files exist.
	seenOnDisk := make(map[string]struct{}, len(manifest.Files))
	err = fs.WalkDir(root.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: unexpected symlink %q in testdata", ErrInvalidArchive, rel)
		}
		if d.IsDir() {
			return nil
		}
		if rel == "MANIFEST.json" || rel == "SHA256SUMS" {
			return nil
		}
		mf, ok := manifestByPath[rel]
		if !ok {
			return fmt.Errorf("%w: unlisted file %q in testdata", ErrInvalidArchive, rel)
		}
		raw, err := readRootFile(root, rel, maxBinaryFileBytes)
		if err != nil {
			return fmt.Errorf("%w: read %q: %w", ErrInvalidArchive, rel, err)
		}
		if int64(len(raw)) != mf.Bytes {
			return fmt.Errorf("%w: %q byte size %d != manifest %d", ErrChecksumMismatch, rel, len(raw), mf.Bytes)
		}
		gotSHA := spec.SHA256Hex(raw)
		if gotSHA != mf.SHA256 {
			return fmt.Errorf("%w: %q sha256 %s != manifest %s", ErrChecksumMismatch, rel, gotSHA, mf.SHA256)
		}
		seenOnDisk[rel] = struct{}{}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(seenOnDisk) != len(manifest.Files) {
		var missing []string
		for _, mf := range manifest.Files {
			if _, ok := seenOnDisk[mf.Path]; !ok {
				missing = append(missing, mf.Path)
			}
		}
		slices.Sort(missing)
		return nil, fmt.Errorf("%w: missing %d testdata file(s), first=%q", ErrChecksumMismatch, len(missing), missing[0])
	}

	return &ManifestVerification{
		Manifest:       manifest,
		Checksums:      checksums,
		ManifestSHA256: spec.SHA256Hex(manifestRaw),
		VerifiedFiles:  len(seenOnDisk),
	}, nil
}

func parseSHA256SUMS(raw []byte) ([]ChecksumEntry, error) {
	var out []ChecksumEntry
	sc := bufio.NewScanner(bytes.NewReader(raw))
	lineNum := 0
	for sc.Scan() {
		lineNum++
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		// Standard sha256sum format: "<64-hex>  <path>"
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("%w: SHA256SUMS line %d malformed", ErrChecksumMismatch, lineNum)
		}
		digest, relPath := parts[0], filepath.ToSlash(parts[1])
		if !spec.IsValidSHA256(digest) {
			return nil, fmt.Errorf("%w: SHA256SUMS line %d invalid sha256 %q", ErrChecksumMismatch, lineNum, digest)
		}
		clean := path.Clean(relPath)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != relPath {
			return nil, fmt.Errorf("%w: SHA256SUMS line %d invalid path %q", ErrChecksumMismatch, lineNum, relPath)
		}
		out = append(out, ChecksumEntry{
			SHA256: digest,
			Path:   relPath,
		})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%w: scan SHA256SUMS: %w", ErrChecksumMismatch, err)
	}
	return out, nil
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
		return nil, fmt.Errorf("%w: %s size %d exceeds %d bytes", spec.ErrBudgetExceeded, relPath, info.Size(), limit)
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
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", spec.ErrBudgetExceeded, relPath, limit)
	}
	return raw, nil
}

func decodeStrictJSON(raw []byte, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return fmt.Errorf("%w: empty json payload", ErrInvalidArchive)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return fmt.Errorf("unexpected trailing JSON token")
	}
	return nil
}
