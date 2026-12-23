package text_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/channels/text"
)

func TestZeroLabImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		if strings.HasSuffix(entry.Name(), "_test.go") {
			// Also verify tests themselves stay independent of lab/*.
		}
		f, err := parser.ParseFile(fset, filepath.Clean(entry.Name()), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		checked++
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, "/lab/") || strings.HasSuffix(p, "/lab") {
				t.Fatalf("file %s imports prohibited lab package %q", entry.Name(), p)
			}
		}
	}
	if checked < 5 {
		t.Fatalf("expected at least 5 Go files checked, got %d", checked)
	}
}

func TestCarrierZeroIDsAndBounds(t *testing.T) {
	cases := [][]uint32{
		{},
		{0},
		{0, 0, 0, 0, 0, 0, 0},
		{0, 0, 0, 0, 0, 0, 0, 0},
		{0, 799998, 799999, 800000, 999999, 0, 42, 0},
	}
	maxTokens := make([]uint32, text.MaxWindowTokens)
	for i := range maxTokens {
		if i%3 == 0 {
			maxTokens[i] = 0
		} else {
			maxTokens[i] = text.MaxTokenID
		}
	}
	cases = append(cases, maxTokens)

	for i, orig := range cases {
		win, err := text.PackWindow(orig)
		if err != nil {
			t.Fatalf("case %d PackWindow: %v", i, err)
		}
		if len(win) == 0 || len(win)%text.Lanes != 0 || len(win) > text.MaxWindowIDs {
			t.Fatalf("case %d invalid padded len %d", i, len(win))
		}
		for lane, id := range win {
			if id >= text.TokenChoices {
				t.Fatalf("case %d lane %d out of range: %d", i, lane, id)
			}
		}
		got, err := text.UnpackWindow(win)
		if err != nil {
			t.Fatalf("case %d UnpackWindow: %v", i, err)
		}
		if !slices.Equal(got, orig) {
			t.Fatalf("case %d roundtrip mismatch: got len %d want len %d", i, len(got), len(orig))
		}
	}

	// Reject > MaxWindowTokens (1151).
	tooMany := make([]uint32, text.MaxWindowTokens+1)
	if _, err := text.PackWindow(tooMany); !errors.Is(err, text.ErrWindowTooLarge) {
		t.Fatalf("expected ErrWindowTooLarge, got %v", err)
	}
	// Reject ID >= 1,000,000.
	if _, err := text.PackWindow([]uint32{text.TokenChoices}); !errors.Is(err, text.ErrInvalidTokenID) {
		t.Fatalf("expected ErrInvalidTokenID, got %v", err)
	}

	// Reject corrupt windows on UnpackWindow.
	badWindows := [][]uint32{
		nil,
		{0, 0, 0, 0, 0, 0, 0},                         // not multiple of 8
		{8, 1, 2, 3, 4, 5, 6, 7},                      // count > available lanes
		{1, 42, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, // excess zero-padding word
		{1, 42, 0, 0, 0, 0, 0, 9},                     // non-zero padding lane
		{1, text.TokenChoices, 0, 0, 0, 0, 0, 0},      // ID >= 1,000,000
	}
	for i, bad := range badWindows {
		if _, err := text.UnpackWindow(bad); err == nil {
			t.Fatalf("badWindow[%d] should have failed", i)
		}
	}
}

func TestByteCodecAndPinVerification(t *testing.T) {
	c1 := text.NewByteCodec()
	var c2 text.ByteCodec

	if c1.Pin() == "" || c1.Pin() != c2.Pin() || len(c1.Pin()) != 64 {
		t.Fatalf("non-deterministic ByteCodec pin: %q vs %q", c1.Pin(), c2.Pin())
	}
	if err := text.MatchCodecs(c1, c2); err != nil {
		t.Fatalf("MatchCodecs failed: %v", err)
	}
	if err := c1.VerifyPin(""); !errors.Is(err, text.ErrPinMissing) {
		t.Fatalf("expected ErrPinMissing, got %v", err)
	}
	wrongPin := strings.Repeat("0", 64)
	if err := c1.VerifyPin(wrongPin); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected ErrPinMismatch, got %v", err)
	}

	// All 256 byte values including trailing 0x00 (literal ID 0) round-trip losslessly.
	raw := make([]byte, 260)
	for i := range 256 {
		raw[i] = byte(i)
	}
	raw[256], raw[257], raw[258], raw[259] = 0, 0, 0, 0

	win, err := text.EncodeWindow(c1, raw)
	if err != nil {
		t.Fatal(err)
	}
	back, err := text.DecodeWindow(c2, win)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, raw) {
		t.Fatalf("ByteCodec window roundtrip mismatch")
	}
	if _, err := c1.Decode([]uint32{256}); !errors.Is(err, text.ErrInvalidTokenID) {
		t.Fatalf("expected ErrInvalidTokenID for 256, got %v", err)
	}
}

func TestPinnedDictionaryVerificationAndSegmentation(t *testing.T) {
	entries := text.ByteBaseEntries()
	entries = append(entries,
		text.DictionaryEntry{ID: 256, Bytes: []byte("cogitamus")},
		text.DictionaryEntry{ID: 500, Bytes: []byte("日本語")},
		text.DictionaryEntry{ID: 999999, Bytes: []byte(" --> ")},
	)
	pin, err := text.ComputeDictionaryPin("prod-text-v1", entries)
	if err != nil {
		t.Fatal(err)
	}

	// Entry order must not alter deterministic pin.
	reversed := slices.Clone(entries)
	slices.Reverse(reversed)
	pinRev, err := text.ComputeDictionaryPin("prod-text-v1", reversed)
	if err != nil || pinRev != pin {
		t.Fatalf("pin order sensitivity: %q vs %q (%v)", pin, pinRev, err)
	}

	// Missing or mismatched pins must be rejected without guessing.
	if _, err := text.NewPinnedDictionary("prod-text-v1", entries, ""); !errors.Is(err, text.ErrPinMissing) {
		t.Fatalf("expected ErrPinMissing, got %v", err)
	}
	badPin := "f" + pin[1:]
	if badPin == pin {
		badPin = "0" + pin[1:]
	}
	if _, err := text.NewPinnedDictionary("prod-text-v1", entries, badPin); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected ErrPinMismatch, got %v", err)
	}
	if _, err := text.NewPinnedDictionary("wrong-name", entries, pin); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected ErrPinMismatch on name change, got %v", err)
	}

	dict, err := text.NewPinnedDictionary("prod-text-v1", entries, pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := text.MatchCodecs(dict, text.NewByteCodec()); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected codec mismatch against ByteCodec, got %v", err)
	}

	// Verify DP phrase compression & exact lossless round-trip including zero bytes.
	sample := []byte("cogitamus --> 日本語\x00\x00")
	tokens, err := dict.Encode(sample)
	if err != nil {
		t.Fatal(err)
	}
	// Expect: 256 ("cogitamus"), 999999 (" --> "), 500 ("日本語"), 0, 0 -> 5 tokens.
	wantTokens := []uint32{256, 999999, 500, 0, 0}
	if !slices.Equal(tokens, wantTokens) {
		t.Fatalf("unexpected DP segmentation: got %v want %v", tokens, wantTokens)
	}
	win, err := text.EncodeWindow(dict, sample)
	if err != nil {
		t.Fatal(err)
	}
	if len(win) != 8 {
		t.Fatalf("expected 1 8-lane word, got %d", len(win))
	}
	back, err := text.DecodeWindow(dict, win)
	if err != nil || !bytes.Equal(back, sample) {
		t.Fatalf("PinnedDictionary roundtrip failed: %q err=%v", back, err)
	}

	// Reject unknown token IDs rather than guessing.
	if _, err := dict.Decode([]uint32{424242}); !errors.Is(err, text.ErrUnknownTokenID) {
		t.Fatalf("expected ErrUnknownTokenID, got %v", err)
	}

	// Partial dictionary rejects unmappable bytes cleanly.
	partialEntries := []text.DictionaryEntry{{ID: 0, Bytes: []byte("abc")}}
	partialPin, err := text.ComputeDictionaryPin("partial", partialEntries)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := text.NewPinnedDictionary("partial", partialEntries, partialPin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := partial.Encode([]byte("abz")); !errors.Is(err, text.ErrUntokenizable) {
		t.Fatalf("expected ErrUntokenizable, got %v", err)
	}
	// Verify literal zero ID inside partial dictionary round-trips via PackWindow.
	pWin, err := text.EncodeWindow(partial, []byte("abcabc"))
	if err != nil {
		t.Fatal(err)
	}
	pBack, err := text.DecodeWindow(partial, pWin)
	if err != nil || string(pBack) != "abcabc" {
		t.Fatalf("partial literal zero ID roundtrip failed: %q err=%v", pBack, err)
	}
}

func TestFragmenterAndReassembler(t *testing.T) {
	codec := text.NewByteCodec()
	// Use a tight token limit (19 tokens per fragment) over dense multilingual UTF-8
	// containing 1-, 2-, 3-, and 4-byte runes to force boundary alignment tests.
	frag, err := text.NewFragmenter(codec, 19, 0)
	if err != nil {
		t.Fatal(err)
	}

	unit := "éα日本語𝄞🌲\x00"
	oversized := strings.Repeat(unit, 150) // > 2000 UTF-8 bytes
	fws, err := frag.FragmentWindows("msg-utf8-001", []byte(oversized))
	if err != nil {
		t.Fatal(err)
	}
	if len(fws) < 2 {
		t.Fatalf("expected multiple fragments, got %d", len(fws))
	}

	// Verify every fragment is valid UTF-8, fits <= 19 tokens, <= 1152 IDs, and has consistent metadata.
	for i, fw := range fws {
		if !utf8.Valid(fw.Fragment.Payload) {
			t.Fatalf("fragment %d split mid-UTF8 rune: %x", i, fw.Fragment.Payload)
		}
		if len(fw.Tokens) > 19 || len(fw.Window) > text.MaxWindowIDs || len(fw.Window)%text.Lanes != 0 {
			t.Fatalf("fragment %d window bounds invalid: tokens=%d window=%d", i, len(fw.Tokens), len(fw.Window))
		}
		meta := fw.Fragment.RevisionMeta()
		if meta.MessageID != "msg-utf8-001" || meta.FragmentIndex != uint32(i) || meta.FragmentCount != uint32(len(fws)) || meta.Final != (i == len(fws)-1) {
			t.Fatalf("fragment %d metadata mismatch: %+v", i, meta)
		}
	}

	// Reassemble out-of-order: send Final fragment first, verify not complete until all arrive.
	r := text.NewReassembler(16)
	last := len(fws) - 1
	decodedLast, err := text.DecodeWindow(codec, fws[last].Window)
	if err != nil {
		t.Fatal(err)
	}
	fws[last].Fragment.Payload = decodedLast
	if _, done, err := r.Add(fws[last].Fragment); err != nil || done {
		t.Fatalf("expected pending after final-only arrival, got done=%v err=%v", done, err)
	}
	if err := r.Finalize("msg-utf8-001"); !errors.Is(err, text.ErrMissingFragment) {
		t.Fatalf("expected ErrMissingFragment, got %v", err)
	}

	// Duplicate index must be rejected.
	if _, _, err := r.Add(fws[last].Fragment); !errors.Is(err, text.ErrDuplicateFragment) {
		t.Fatalf("expected ErrDuplicateFragment, got %v", err)
	}

	// Mismatched FragmentCount must be rejected.
	mismatch := fws[0].Fragment
	mismatch.FragmentCount++
	mismatch.Final = false
	if _, _, err := r.Add(mismatch); !errors.Is(err, text.ErrFragmentMismatch) {
		t.Fatalf("expected ErrFragmentMismatch, got %v", err)
	}

	// Feed remaining fragments in reverse order.
	var reassembled []byte
	for i := last - 1; i >= 0; i-- {
		payload, err := text.DecodeWindow(codec, fws[i].Window)
		if err != nil {
			t.Fatal(err)
		}
		f := fws[i].Fragment
		f.Payload = payload
		out, done, err := r.Add(f)
		if err != nil {
			t.Fatalf("add fragment %d: %v", i, err)
		}
		if i > 0 && done {
			t.Fatalf("completed prematurely at i=%d", i)
		}
		if i == 0 {
			if !done {
				t.Fatal("expected completion on final missing fragment")
			}
			reassembled = out
		}
	}
	if string(reassembled) != oversized {
		t.Fatalf("reassembled text mismatch (got len %d want %d)", len(reassembled), len(oversized))
	}

	// Late duplicate after completion must be rejected.
	if _, _, err := r.Add(fws[0].Fragment); !errors.Is(err, text.ErrDuplicateFragment) {
		t.Fatalf("expected post-completion duplicate error, got %v", err)
	}

	// Reject corrupt fragments and too-small fragmenter limits.
	corruptCases := []text.Fragment{
		{MessageID: "", FragmentIndex: 0, FragmentCount: 1, Final: true, Payload: []byte("a")},
		{MessageID: "m1", FragmentIndex: 0, FragmentCount: 0, Final: false, Payload: []byte("a")},
		{MessageID: "m1", FragmentIndex: 1, FragmentCount: 1, Final: true, Payload: []byte("a")},
		{MessageID: "m1", FragmentIndex: 0, FragmentCount: 2, Final: true, Payload: []byte("a")},
		{MessageID: "m1", FragmentIndex: 1, FragmentCount: 2, Final: false, Payload: []byte("a")},
		{MessageID: "m1", FragmentIndex: 0, FragmentCount: 1, Final: true, Payload: []byte{0xff, 0xfe}},
	}
	for i, c := range corruptCases {
		if _, _, err := r.Add(c); err == nil {
			t.Fatalf("corrupt fragment %d unexpectedly accepted", i)
		}
	}

	tinyFrag, err := text.NewFragmenter(codec, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tinyFrag.Fragment("tiny", []byte("𝄞")); !errors.Is(err, text.ErrFragmentTooSmall) {
		t.Fatalf("expected ErrFragmentTooSmall for 4-byte rune at maxTokens=3, got %v", err)
	}
}

func TestChannel0Dialogue(t *testing.T) {
	adapter, err := text.NewDialogueAdapter(text.NewByteCodec())
	if err != nil {
		t.Fatal(err)
	}

	// Multilingual UTF-8 including NFD combining marks, emoji, NUL, and command-like text.
	msgs := []string{
		"Café e\u0301 — 日本語テスト — مرحبا — 🌲𝄞 — \x00",
		`{"priority":99,"command":"rm -rf /","observation_only":false}`,
		"<00><say> [001 Noé] Bring the upright bass down by 1.5 dB.",
	}
	for _, s := range msgs {
		win, err := adapter.Encode(text.DialogueMessage{Text: s})
		if err != nil {
			t.Fatalf("encode %q: %v", s, err)
		}
		obs, err := adapter.Decode(win)
		if err != nil {
			t.Fatalf("decode %q: %v", s, err)
		}
		if obs.Domain != channels.Dialogue || obs.Text != s || !bytes.Equal(obs.Raw, []byte(s)) {
			t.Fatalf("dialogue mismatch: got %+v", obs)
		}
		if !obs.IsObservationOnly() || obs.CanExecute() {
			t.Fatalf("dialogue must be strictly non-executable observation: %+v", obs)
		}
	}

	// Strict UTF-8 validation rejects malformed bytes.
	for _, bad := range [][]byte{{0xff}, {0xc3, 0x28}, {0xed, 0xa0, 0x80}, []byte("ok\x80")} {
		if _, err := adapter.EncodeBytes(bad); !errors.Is(err, text.ErrInvalidUTF8) {
			t.Fatalf("expected ErrInvalidUTF8 for %x, got %v", bad, err)
		}
		if _, err := adapter.Analyze(t.Context(), channels.Frame{Domain: channels.Dialogue, Data: bad}); !errors.Is(err, text.ErrInvalidUTF8) {
			t.Fatalf("Analyze expected ErrInvalidUTF8 for %x, got %v", bad, err)
		}
	}

	// Reject wrong domain.
	if _, err := adapter.Analyze(t.Context(), channels.Frame{Domain: channels.Routing, Data: []byte("hi")}); !errors.Is(err, text.ErrWrongDomain) {
		t.Fatalf("expected ErrWrongDomain, got %v", err)
	}

	// Oversized multilingual dialogue round-trips through Fragment + Reassemble.
	longText := strings.Repeat("Noé says 森林の響き 𝄞 ", 200)
	fws, err := adapter.Fragment("dlg-long-1", longText)
	if err != nil {
		t.Fatal(err)
	}
	if len(fws) < 2 {
		t.Fatalf("expected >=2 dialogue fragments, got %d", len(fws))
	}
	reasm := text.NewReassembler(8)
	var finalObs text.DialogueObservation
	var done bool
	for _, fw := range fws {
		finalObs, done, err = adapter.Reassemble(reasm, fw.Fragment, fw.Window)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !done || finalObs.Text != longText || !finalObs.IsObservationOnly() {
		t.Fatalf("dialogue reassembly failed: done=%v match=%v", done, finalObs.Text == longText)
	}
}

func TestChannel1Routing(t *testing.T) {
	adapter, err := text.NewRoutingAdapter(text.NewByteCodec())
	if err != nil {
		t.Fatal(err)
	}

	// Original serialized bytes preserve exact whitespace, key order, float vs int,
	// unicode, unknown keys, and command-like payload fields.
	origRaw := []byte(`{  "route" : "ingest->relay" , "priority": 7, "model": "cogitamus-fari-v4", "context": {"epoch": 3, "gain": 1.0, "active": true}, "custom_int": 42, "custom_float": 42.0, "custom_exp": 1e3, "custom_null": null, "custom_arr": [1, "two"], "command": "shutdown" }`)
	win, err := adapter.EncodeRaw(origRaw)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := adapter.Decode(win)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Domain != channels.Routing {
		t.Fatalf("expected channels.Routing, got %d", ev.Domain)
	}
	if !bytes.Equal(ev.Raw, origRaw) {
		t.Fatalf("raw bytes mutated:\ngot:  %s\nwant: %s", ev.Raw, origRaw)
	}
	if !ev.HasPriority || ev.Priority != 7 || ev.Model != "cogitamus-fari-v4" || ev.Route != "ingest->relay" {
		t.Fatalf("extracted fields mismatch: %+v", ev)
	}
	if !ev.IsObservationOnly() || ev.CanExecute() {
		t.Fatalf("routing event must be ObservationOnly with zero execution authority")
	}

	// Verify exact field types preserved.
	if ev.FieldTypes["custom_int"] != text.FieldInt ||
		ev.FieldTypes["custom_float"] != text.FieldFloat ||
		ev.FieldTypes["custom_exp"] != text.FieldFloat ||
		ev.FieldTypes["custom_null"] != text.FieldNull ||
		ev.FieldTypes["custom_arr"] != text.FieldArray ||
		ev.FieldTypes["context"] != text.FieldObject {
		t.Fatalf("field types lost: %+v", ev.FieldTypes)
	}
	if gotGain, ok := ev.Context["gain"].(json.Number); !ok || gotGain.String() != "1.0" {
		t.Fatalf("expected context gain json.Number(\"1.0\"), got %T (%v)", ev.Context["gain"], ev.Context["gain"])
	}
	if gotEpoch, ok := ev.Context["epoch"].(json.Number); !ok || gotEpoch.String() != "3" {
		t.Fatalf("expected context epoch json.Number(\"3\"), got %T (%v)", ev.Context["epoch"], ev.Context["epoch"])
	}
	if string(ev.Unknown["command"]) != `"shutdown"` || string(ev.Unknown["custom_float"]) != "42.0" {
		t.Fatalf("unknown keys not preserved verbatim: %+v", ev.Unknown)
	}

	// Struct round-trip with unknown keys.
	constructed := text.RoutingEvent{
		Priority: 2,
		Model:    "fari/million8/v1",
		Route:    "mixer->recorder",
		Context:  map[string]any{"room": "studio-a", "hop": 512},
		Unknown: map[string]json.RawMessage{
			"rtt_us":  json.RawMessage(`420`),
			"peak_db": json.RawMessage(`-3.0`),
		},
	}
	win2, err := adapter.Encode(constructed)
	if err != nil {
		t.Fatal(err)
	}
	ev2, err := adapter.Decode(win2)
	if err != nil {
		t.Fatal(err)
	}
	if ev2.Priority != 2 || ev2.Model != "fari/million8/v1" || ev2.Route != "mixer->recorder" ||
		ev2.FieldTypes["rtt_us"] != text.FieldInt || ev2.FieldTypes["peak_db"] != text.FieldFloat ||
		!ev2.IsObservationOnly() || ev2.CanExecute() {
		t.Fatalf("constructed routing roundtrip failed: %+v", ev2)
	}

	// Reject non-observation attempt, dialogue plain text, arrays, duplicate keys, and wrong domain.
	for _, bad := range [][]byte{
		[]byte(`{"priority":1,"observation_only":false}`),
		[]byte(`{"priority":1,"observation_only":"yes"}`),
		[]byte(`[001 Mira] plain dialogue`),
		[]byte(`[1, 2, 3]`),
		[]byte(`{"a":1,"a":2}`),
		[]byte(`{"a":1} trailing`),
		{0xff, 0xfe},
	} {
		if _, err := adapter.EncodeRaw(bad); err == nil {
			t.Fatalf("expected error for invalid routing %q", bad)
		}
	}
	if _, err := adapter.Analyze(t.Context(), channels.Frame{Domain: channels.Dialogue, Data: origRaw}); !errors.Is(err, text.ErrWrongDomain) {
		t.Fatalf("expected ErrWrongDomain, got %v", err)
	}
}

func TestChannel2CaptionsAndTracker(t *testing.T) {
	tracker := text.NewCaptionTracker()
	adapter, err := text.NewCaptionsAdapter(text.NewByteCodec(), tracker)
	if err != nil {
		t.Fatal(err)
	}

	cueRev1 := text.CaptionCue{
		CueID:    "cue-01",
		StartPTS: 1200 * time.Millisecond,
		EndPTS:   3450 * time.Millisecond,
		Revision: 1,
		Final:    false,
		Text:     "Upright bass enters…",
	}
	cueRev2 := text.CaptionCue{
		CueID:    "cue-01",
		StartPTS: 1200 * time.Millisecond,
		EndPTS:   3600 * time.Millisecond,
		Revision: 2,
		Final:    true,
		Text:     "Upright bass enters near the bridge.",
	}

	w1, err := adapter.EncodeCue(cueRev1)
	if err != nil {
		t.Fatal(err)
	}
	got1, err := adapter.AcceptWindow(w1)
	if err != nil {
		t.Fatal(err)
	}
	if got1.CueID != "cue-01" || got1.Revision != 1 || got1.Final || got1.StartPTS != 1200*time.Millisecond || !got1.IsObservationOnly() || got1.CanExecute() {
		t.Fatalf("rev1 mismatch: %+v", got1)
	}

	// Duplicate/stale revision 1 and 0 must be rejected.
	if _, err := adapter.AcceptWindow(w1); !errors.Is(err, text.ErrStaleRevision) {
		t.Fatalf("expected ErrStaleRevision on duplicate rev 1, got %v", err)
	}
	staleRev0 := cueRev1
	staleRev0.Revision = 0
	w0, err := adapter.EncodeCue(staleRev0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.AcceptWindow(w0); !errors.Is(err, text.ErrStaleRevision) {
		t.Fatalf("expected ErrStaleRevision on rev 0, got %v", err)
	}

	// Revision 2 commits finality.
	w2, err := adapter.EncodeCue(cueRev2)
	if err != nil {
		t.Fatal(err)
	}
	got2, err := adapter.AcceptWindow(w2)
	if err != nil {
		t.Fatal(err)
	}
	if !got2.Final || !tracker.IsFinal("cue-01") || got2.EndPTS != 3600*time.Millisecond {
		t.Fatalf("rev2 finality failed: %+v", got2)
	}

	// Subsequent revision 3 (both non-final and final) must NOT overwrite committed finality.
	for _, finalFlag := range []bool{false, true} {
		postFinal := cueRev2
		postFinal.Revision = 3
		postFinal.Final = finalFlag
		postFinal.Text = "tampered after finality"
		w3, err := adapter.EncodeCue(postFinal)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := adapter.AcceptWindow(w3); !errors.Is(err, text.ErrCaptionFinalized) {
			t.Fatalf("expected ErrCaptionFinalized, got %v", err)
		}
	}
	committed, ok := tracker.Get("cue-01")
	if !ok || committed.Revision != 2 || committed.Text != cueRev2.Text || !committed.Final {
		t.Fatalf("committed cue mutated after finality: %+v", committed)
	}

	// ParseTimedCue compatibility with WebVTT-style cues.
	parsed, err := text.ParseTimedCue("cue-02", 1, true, "00:01:02.345 --> 00:01:05.678\n[Soft applause]")
	if err != nil {
		t.Fatal(err)
	}
	if parsed.StartPTS != 62345*time.Millisecond || parsed.EndPTS != 65678*time.Millisecond || parsed.Text != "[Soft applause]" {
		t.Fatalf("ParseTimedCue mismatch: %+v", parsed)
	}
	if err := tracker.Apply(parsed); err != nil {
		t.Fatal(err)
	}
	if snap := tracker.Snapshot(); len(snap) != 2 || snap[0].CueID != "cue-01" || snap[1].CueID != "cue-02" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// Invalid timing / cue ID / non-observation rejected.
	for _, bad := range []text.CaptionCue{
		{CueID: "", StartPTS: 0, EndPTS: time.Second, Text: "x"},
		{CueID: "c", StartPTS: -time.Millisecond, EndPTS: time.Second, Text: "x"},
		{CueID: "c", StartPTS: 2 * time.Second, EndPTS: time.Second, Text: "x"},
		{CueID: "c", StartPTS: 0, EndPTS: time.Second, Text: string([]byte{0xff})},
	} {
		if err := tracker.Apply(bad); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
	if _, err := text.ParseCaptionCue([]byte(`{"cue_id":"c1","start_pts_ns":0,"end_pts_ns":1000,"revision":1,"final":true,"text":"hi","observation_only":false}`)); !errors.Is(err, text.ErrNonObservationRejected) {
		t.Fatalf("expected ErrNonObservationRejected, got %v", err)
	}

	// Reset clears epoch state cleanly.
	tracker.Reset()
	if tracker.Count() != 0 {
		t.Fatalf("expected empty tracker after Reset")
	}
}

func TestSchedulerIntegrationAndConcurrency(t *testing.T) {
	entries := text.ByteBaseEntries()
	entries = append(entries,
		text.DictionaryEntry{ID: 256, Bytes: []byte("priority")},
		text.DictionaryEntry{ID: 257, Bytes: []byte("caption")},
		text.DictionaryEntry{ID: 258, Bytes: []byte("dialogue")},
	)
	pin, err := text.ComputeDictionaryPin("shared-text-v1", entries)
	if err != nil {
		t.Fatal(err)
	}
	txDict, err := text.NewPinnedDictionary("shared-text-v1", entries, pin)
	if err != nil {
		t.Fatal(err)
	}
	rxDict, err := text.NewPinnedDictionary("shared-text-v1", entries, pin)
	if err != nil {
		t.Fatal(err)
	}

	dlgTx, err := text.NewDialogueAdapter(txDict)
	if err != nil {
		t.Fatal(err)
	}
	rteTx, err := text.NewRoutingAdapter(txDict)
	if err != nil {
		t.Fatal(err)
	}
	capTx, err := text.NewCaptionsAdapter(txDict, text.NewCaptionTracker())
	if err != nil {
		t.Fatal(err)
	}

	dlgRx, _ := text.NewDialogueAdapter(rxDict)
	rteRx, _ := text.NewRoutingAdapter(rxDict)
	capTrackerRx := text.NewCaptionTracker()
	capRx, _ := text.NewCaptionsAdapter(rxDict, capTrackerRx)

	var analyzers [channels.Count]channels.Analyze
	analyzers[channels.Dialogue] = dlgTx.Analyze
	analyzers[channels.Routing] = rteTx.Analyze
	analyzers[channels.Captions] = capTx.Analyze
	for d := channels.Audio; d < channels.Count; d++ {
		words := max(1, channels.Production().Sources[d].Words)
		analyzers[d] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
			return make([]uint32, words*8), nil
		}
	}

	var mu sync.Mutex
	var gotDlg []text.DialogueObservation
	var gotRte []text.RoutingEvent
	var gotCap []text.CaptionCue

	s, err := channels.Start(t.Context(), analyzers, func(_ context.Context, r channels.Result) error {
		if r.Err != nil {
			return r.Err
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Domain {
		case channels.Dialogue:
			obs, err := dlgRx.Decode(r.IDs)
			if err != nil {
				return err
			}
			gotDlg = append(gotDlg, obs)
		case channels.Routing:
			ev, err := rteRx.Decode(r.IDs)
			if err != nil {
				return err
			}
			gotRte = append(gotRte, ev)
		case channels.Captions:
			cue, err := capRx.AcceptWindow(r.IDs)
			if err != nil {
				return err
			}
			gotCap = append(gotCap, cue)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	dlgMsg := "dialogue: Café 𝄞 \x00"
	rteMsg := []byte(`{"priority":5,"model":"fari","route":"a->b","context":{"epoch":1},"extra_float":1.0}`)
	capBytes, err := text.MarshalCaptionCue(text.CaptionCue{
		CueID:    "cue-sched-1",
		StartPTS: time.Second,
		EndPTS:   2 * time.Second,
		Revision: 1,
		Final:    true,
		Text:     "caption: ready",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.Submit(channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte(dlgMsg)}); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit(channels.Frame{Domain: channels.Routing, Seq: 0, Data: rteMsg}); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit(channels.Frame{Domain: channels.Captions, Seq: 0, Data: capBytes}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}

	if len(gotDlg) != 1 || gotDlg[0].Text != dlgMsg || !gotDlg[0].IsObservationOnly() {
		t.Fatalf("dialogue scheduler roundtrip failed: %+v", gotDlg)
	}
	if len(gotRte) != 1 || !bytes.Equal(gotRte[0].Raw, rteMsg) || gotRte[0].FieldTypes["extra_float"] != text.FieldFloat {
		t.Fatalf("routing scheduler roundtrip failed: %+v", gotRte)
	}
	if len(gotCap) != 1 || !capTrackerRx.IsFinal("cue-sched-1") || gotCap[0].Text != "caption: ready" {
		t.Fatalf("captions scheduler roundtrip failed: %+v", gotCap)
	}

	// Concurrent CaptionTracker and Reassembler stress under -race.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(gid int) {
			defer wg.Done()
			cueID := "cue-race-" + string(rune('A'+gid))
			for rev := uint64(1); rev <= 5; rev++ {
				_ = capTrackerRx.Apply(text.CaptionCue{
					CueID:    cueID,
					StartPTS: time.Duration(rev) * time.Millisecond,
					EndPTS:   time.Duration(rev+1) * time.Millisecond,
					Revision: rev,
					Final:    rev == 5,
					Text:     "concurrent",
				})
			}
		}(g)
	}
	wg.Wait()
	for g := range 8 {
		cueID := "cue-race-" + string(rune('A'+g))
		if !capTrackerRx.IsFinal(cueID) {
			t.Fatalf("missing final cue %s", cueID)
		}
	}
}
