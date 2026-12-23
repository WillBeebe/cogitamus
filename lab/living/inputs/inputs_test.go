package inputs

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStreams(t *testing.T) {
	for _, kind := range []string{"routing", "dialogue", "captions"} {
		t.Run(kind, func(t *testing.T) {
			a := Messages(kind, 71, 500)
			if !slices.Equal(a[:50], Messages(kind, 71, 50)) || slices.Equal(a, Messages(kind, 42, 500)) {
				t.Fatal("seed or prefix instability")
			}
			if len(Messages(kind, 71, 0)) != 0 {
				t.Fatal("nonempty zero count")
			}
			seen := map[string]bool{}
			for _, s := range a {
				if seen[s] || s == "" || !utf8.ValidString(s) || strings.HasSuffix(s, "\n") {
					t.Fatalf("invalid message %q", s)
				}
				seen[s] = true
				if kind == "routing" && !json.Valid([]byte(s)) {
					t.Fatal("invalid routing JSON")
				}
				if kind == "captions" && (!strings.Contains(s, " --> ") || strings.Count(s, "\n") != 1) {
					t.Fatal("invalid cue")
				}
				ids := Literal(s)
				back, err := DecodeLiteral(ids)
				if err != nil || back != s {
					t.Fatal(err, back)
				}
			}
		})
	}
}

func TestLiteral(t *testing.T) {
	for _, s := range []string{"", "\x00", "abcdefg", "12345678", "abcdefgh𝄞", "🌲α\n\r\t\x00", "<00><say>"} {
		ids := Literal(s)
		if len(ids)%8 != 0 || len(ids)-len(s) >= 8 {
			t.Fatalf("wrong padding %v", ids)
		}
		for i, v := range ids {
			if i < len(s) && v != uint32(s[i]) || i >= len(s) && v != 256 {
				t.Fatalf("wrong literal %v", ids)
			}
		}
		back, err := DecodeLiteral(ids)
		if err != nil || back != s {
			t.Fatalf("roundtrip %q %v", back, err)
		}
	}
	for _, ids := range [][]uint32{{7}, {256, 256, 256, 256, 256, 256, 256, 256}, {1, 2, 3, 256, 5, 6, 7, 8}, {257, 0, 0, 0, 0, 0, 0, 0}, {255, 0, 0, 0, 0, 0, 0, 0}} {
		if _, err := DecodeLiteral(ids); err == nil {
			t.Fatal("accepted invalid literal", ids)
		}
	}
}
