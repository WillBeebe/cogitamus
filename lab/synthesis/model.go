// Package synthesis fits a class-conditional vocabulary and name bigrams.
// A grammar chooses a token class. Its distribution is count(token)/sum(counts).
package synthesis

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Model retains integer counts for deterministic sampling without quantization.
type Model struct {
	Format       string                    `json:"format"`
	CorpusSHA256 string                    `json:"corpus_sha256"`
	Files        int                       `json:"files"`
	Names        map[string]int            `json:"names"`
	Texts        map[string]int            `json:"texts"`
	Numbers      map[string]int            `json:"numbers"`
	Operators    map[string]int            `json:"operators"`
	Next         map[string]map[string]int `json:"next"`
}

// Fit visits regular .fari sources in stable path order, without following
// symlinks. The corpus digest frames both relative names and raw file bytes.
func Fit(examples fs.FS) (Model, error) {
	return FitFiles(examples, nil)
}

// FitFiles restricts training to a frozen list of example paths. Walk the
// same tree as Fit so a symlink cannot stand in for a missing example.
// A nil list selects every example.
func FitFiles(examples fs.FS, paths []string) (Model, error) {
	wanted := make(map[string]bool, len(paths))
	for _, path := range paths {
		if !fs.ValidPath(path) || !strings.HasSuffix(path, ".fari") || wanted[path] {
			return Model{}, fmt.Errorf("invalid or duplicate example path %q", path)
		}
		wanted[path] = true
	}
	m := Model{
		Format:    "cogito.fari/1",
		Names:     map[string]int{},
		Texts:     map[string]int{},
		Numbers:   map[string]int{},
		Operators: map[string]int{},
		Next:      map[string]map[string]int{},
	}
	h := sha256.New()
	err := fs.WalkDir(examples, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !strings.HasSuffix(path, ".fari") {
			return err
		}
		if paths != nil && !wanted[path] {
			return nil
		}
		delete(wanted, path)
		src, err := fs.ReadFile(examples, path)
		if err != nil {
			return err
		}
		if !utf8.Valid(src) {
			return fmt.Errorf("%s: invalid UTF-8", path)
		}
		fmt.Fprintf(h, "%d:%s%d:", len(path), path, len(src))
		h.Write(src)
		m.Files++
		m.observe(string(src))
		return nil
	})
	if err != nil {
		return Model{}, err
	}
	for _, path := range paths {
		if wanted[path] {
			return Model{}, fmt.Errorf("missing regular example %q", path)
		}
	}
	if m.Files == 0 {
		return Model{}, fmt.Errorf("no .fari examples")
	}
	m.CorpusSHA256 = fmt.Sprintf("%x", h.Sum(nil))
	return m, nil
}

// This lightweight tokenizer spans multiple Fari editions. Consume comments,
// strings, arrows and acoustic glyphs whole so their contents cannot turn into
// unrelated name or comparison counts. Only plain unsigned literals contribute
// numbers. Leave units, fractions, and escaped text to the full compiler.
var token = regexp.MustCompile(`#[^\n]*|"(?:[^"\\\n]|\\.)*(?:"|\n|$)|->|<(?:[a-z_]+|[0-9]{2})>|` +
	`[a-zA-Z_][a-zA-Z_0-9]*|[0-9]+(?:\.[0-9]+)?[a-zA-Z0-9_%]*|==|!=|<=|>=|<|>`)
var name = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func simpleText(token string) bool {
	if len(token) < 2 || len(token) > 50 || token[0] != '"' || token[len(token)-1] != '"' {
		return false
	}
	for _, r := range token[1 : len(token)-1] {
		if r == '\\' || !strconv.IsPrint(r) {
			return false
		}
	}
	return true
}

func (m *Model) observe(src string) {
	prev := ""
	for _, t := range token.FindAllString(src, -1) {
		switch t {
		case "and", "or", "not", "==", "!=", "<", ">", "<=", ">=":
			m.Operators[t]++
		}
		switch {
		case simpleText(t):
			m.Texts[t[1:len(t)-1]]++
		case name.MatchString(t):
			m.Names[t]++
			if prev != "" {
				if m.Next[prev] == nil {
					m.Next[prev] = map[string]int{}
				}
				m.Next[prev][t]++
			}
			prev = t
		case t[0] >= '0' && t[0] <= '9':
			if n, err := strconv.ParseUint(t, 10, 64); err == nil {
				m.Numbers[strconv.FormatUint(n, 10)]++
			}
		}
	}
}
