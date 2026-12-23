package fixture

import (
	"slices"
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	w := []Window{{Kind: "dialogue", IDs: []uint32{1}}, {Kind: "motion", IDs: make([]uint32, 8)}}
	data := "{\"dialogue\":[[0,999999,0]],\"routing\":[],\"captions\":[]}"
	out, err := Tokens(w, strings.NewReader(data))
	if err != nil || !slices.Equal(out[0].IDs, []uint32{3, 0, 999999, 0, 0, 0, 0, 0}) || !slices.Equal(out[1].IDs, w[1].IDs) || len(w[0].IDs) != 1 {
		t.Fatal(out, err)
	}
	for _, s := range []string{data + "[]", strings.Replace(data, "999999", "1000000", 1), strings.Replace(data, "dialogue", "video", 1), strings.Replace(data, "[0,999999,0]", "", 1)} {
		if _, err := Tokens(w, strings.NewReader(s)); err == nil {
			t.Fatal("accepted invalid tokens")
		}
	}
}
