// Package inputs provides deterministic synthetic streams for the living
// vocabulary experiment. It reads no files or external state.
package inputs

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"unicode/utf8"
)

const pad = 256

// Literal encodes the UTF-8 bytes of one message and pads its last word.
// The empty message needs no words. The caller preserves message boundaries.
func Literal(s string) []uint32 {
	ids := make([]uint32, (len(s)+7)/8*8)
	for i := range len(s) {
		ids[i] = uint32(s[i])
	}
	for i := len(s); i < len(ids); i++ {
		ids[i] = pad
	}
	return ids
}

// DecodeLiteral rejects incomplete words, invalid UTF-8, reserved IDs,
// interior padding and noncanonical extra words of padding.
func DecodeLiteral(ids []uint32) (string, error) {
	if len(ids)%8 != 0 {
		return "", errors.New("incomplete literal word")
	}
	n := len(ids)
	for n > 0 && ids[n-1] == pad {
		n--
	}
	if len(ids)-n >= 8 {
		return "", errors.New("excess literal padding")
	}
	b := make([]byte, n)
	for i, x := range ids[:n] {
		if x >= pad {
			return "", errors.New("invalid literal byte")
		}
		b[i] = byte(x)
	}
	if !utf8.Valid(b) {
		return "", errors.New("invalid literal UTF-8")
	}
	return string(b), nil
}

func pick(r *rand.Rand, options ...string) string { return options[r.IntN(len(options))] }

type scene struct {
	part, cue, artifact, room, topic string
}

var scenes = []scene{
	{"upright bass", "the bridge", "a rehearsal tape", "the old station hall", "low-end"},
	{"room microphones", "the first quiet bar", "an engineer’s log", "the riverside studio", "ambience"},
	{"muted trumpet", "the pickup", "a handwritten score", "the upstairs booth", "brass"},
	{"lead vocal", "the last verse", "a second pressing", "the empty theatre", "voice"},
	{"bowed strings", "the key change", "a concert programme", "the winter garden", "strings"},
	{"piano", "the middle eight", "a session photograph", "the assembly room", "keys"},
	{"snare drum", "the first downbeat", "a surviving test disc", "the radio workshop", "rhythm"},
	{"acoustic guitar", "the closing chord", "a marked sleeve", "the stone chapel", "guitar"},
}

// Messages returns count complete messages with no trailing newlines.
// A session moves between recording topics in runs of 9 to 23 messages.
// Generation is prefix-stable. Unknown kinds and negative counts panic.
func Messages(kind string, seed uint64, count int) []string {
	if kind != "dialogue" && kind != "routing" && kind != "captions" {
		panic("unknown fixture kind")
	}
	r := rand.New(rand.NewPCG(seed, 0x5c73ed91))
	result := make([]string, count)
	session := fmt.Sprintf("%016x", seed)
	idx, remaining, elapsed := r.IntN(len(scenes)), 0, 0
	year, source, target := 0, "", ""
	for i := range result {
		if remaining == 0 {
			idx = (idx + 1 + r.IntN(len(scenes)-1)) % len(scenes)
			year = 1930 + r.IntN(70)
			remaining = 9 + r.IntN(15)
			source = pick(r, "ingest", "monitor", "archive", "mixer")
			target = pick(r, "preview", "relay", "recorder", "review")
		}
		s := scenes[idx]
		switch kind {
		case "routing":
			event := pick(r, "route", "ack", "sample", "route", "handoff", "queue", "retry", "clock")
			m := map[string]any{"session": session, "seq": i + 1, "event": event,
				"from": source, "to": target, "track": s.topic, "tick": elapsed}
			switch event {
			case "route":
				m["format"] = pick(r, "pcm16", "pcm24", "float32")
				m["frames"] = 128 << r.IntN(4)
			case "ack":
				m["received"] = max(0, i-r.IntN(4))
				m["rtt_us"] = 200 + r.IntN(8200)
			case "sample":
				m["peak_db"] = float64(-r.IntN(480)) / 10
				m["clipped"] = r.IntN(9) == 0
			case "handoff":
				m["next"] = pick(r, "channel-a", "channel-b", "room-pair")
				m["fade_ms"] = 5 + r.IntN(95)
			case "queue":
				m["depth"] = r.IntN(18)
				m["limit"] = 20
			case "retry":
				m["attempt"] = 1 + r.IntN(4)
				m["reason"] = pick(r, "late", "gap", "busy")
			case "clock":
				m["drift_us"] = r.IntN(301) - 150
			}
			raw, err := json.Marshal(m)
			if err != nil {
				panic(err)
			}
			result[i] = string(raw)
			elapsed += 2 + r.IntN(25)
		case "dialogue":
			var line string
			switch r.IntN(9) {
			case 0:
				line = fmt.Sprintf("Can we hear the %s again, just before %s?", s.part, s.cue)
			case 1:
				line = fmt.Sprintf("I’m looking at %s from %d. Did they really use %s for that take?", s.artifact, year, s.room)
			case 2:
				line = fmt.Sprintf("Bring the %s down by %.1f dB and keep %s untouched.", s.part, float64(1+r.IntN(32))/10, s.cue)
			case 3:
				line = fmt.Sprintf("There’s a little %s under the %s. It starts near bar %d.", pick(r, "flutter", "buzz", "hum", "rustle"), s.part, 1+r.IntN(120))
			case 4:
				line = fmt.Sprintf("The notes mention %s, but I think that was the %d session.", s.room, year+r.IntN(4))
			case 5:
				line = fmt.Sprintf("Go back %d seconds. I want to compare %s with the earlier take.", 2+r.IntN(15), s.cue)
			case 6:
				line = fmt.Sprintf("Save this version before we touch the %s. I like how it sits in the room.", s.part)
			case 7:
				line = fmt.Sprintf("That sounds closer. What happens if we %s after %s?", pick(r, "open the fader", "bypass the filter", "switch to mono"), s.cue)
			case 8:
				line = fmt.Sprintf("I found %s in the %d box. There’s a pencil mark beside %s.", s.artifact, year, s.cue)
			}
			result[i] = fmt.Sprintf("[%03d %s] %s", i+1, pick(r, "Mira", "Sol", "Noé", "Jules"), line)
		case "captions":
			start := elapsed
			elapsed += 1300 + r.IntN(3250)
			var line string
			switch r.IntN(9) {
			case 0:
				line = fmt.Sprintf("[The %s comes forward in the mix.]", s.part)
			case 1:
				line = fmt.Sprintf("Here’s what we heard in %s.", s.room)
			case 2:
				line = fmt.Sprintf("Listen carefully at %s.", s.cue)
			case 3:
				line = fmt.Sprintf("By %d, the ensemble had moved on.", year)
			case 4:
				line = fmt.Sprintf("All we had left was %s.", s.artifact)
			case 5:
				line = fmt.Sprintf("That’s where the %s drops out.", s.part)
			case 6:
				line = pick(r, "[A chair creaks.]", "[Soft applause]", "[Tape winds back.]", "[Quiet laughter]", "[A door closes.]")
			case 7:
				line = fmt.Sprintf("Try counting %d beats from here.", 2+r.IntN(7))
			case 8:
				line = fmt.Sprintf("You can almost hear %s in that pause.", pick(r, "the audience", "somebody breathing", "the street outside"))
			}
			result[i] = fmt.Sprintf("%s --> %s\n%s", stamp(start), stamp(elapsed), line)
			elapsed += r.IntN(450)
		}
		remaining--
	}
	return result
}

func stamp(ms int) string {
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
