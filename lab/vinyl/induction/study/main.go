// Command study is the referee. Only this program imports the composer.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/capture"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/cue"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/ear"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/graph"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/store"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

type phrase struct {
	ID       int   `json:"id"`
	Starts   []int `json:"starts"`
	Duration int   `json:"duration"`
}

// Find the longest sequence reached more than once on the playback path.
func recurring(nodes []graph.Node) phrase {
	starts := make([][]int, len(nodes)+1)
	duration := make([]int, len(nodes)+1)
	var visit func(int, int) int
	visit = func(id, at int) int {
		n := nodes[id-1]
		if n.Kind == graph.Event {
			return at + n.A*20
		}
		starts[id] = append(starts[id], at)
		end := visit(n.B, visit(n.A, at))
		duration[id] = end - at
		return end
	}
	visit(len(nodes), 0)
	var p phrase
	for id, times := range starts {
		if len(times) > 1 && duration[id] > p.Duration {
			p = phrase{id, times, duration[id]}
		}
	}
	return p
}

type report struct {
	Pin          string       `json:"pin"`
	Bytes        int          `json:"bundle_bytes"`
	Frames       int          `json:"input_frames"`
	Nodes        int          `json:"rooms"`
	Atoms        int          `json:"tones"`
	Mixes        int          `json:"mixes"`
	Unique       int          `json:"distinct_events"`
	Joins        int          `json:"joins"`
	Order        []int        `json:"playback_path"`
	Repeat       phrase       `json:"longest_shared_phrase_ms"`
	Optical      float64      `json:"optical_r"`
	Unshared     float64      `json:"without_sharing_r"`
	Replay       float64      `json:"fresh_player_r"`
	Reverse      float64      `json:"reverse_joins_r"`
	WAV          string       `json:"wav_sha256"`
	RejectEmpty  bool         `json:"empty_refused"`
	RejectDamage bool         `json:"damage_refused"`
	Locate       []cue.Result `json:"second_camera"`
}

func corr(x, y []float64) float64 {
	if len(x) != len(y) || len(x) == 0 {
		panic("misaligned audio")
	}
	var a, b, aa, bb, ab float64
	for i, v := range x {
		w := y[i]
		a += v
		b += w
		aa += v * v
		bb += w * w
		ab += v * w
	}
	n := float64(len(x))
	return math.Round(1e8*(ab-a*b/n)/math.Sqrt((aa-a*a/n)*(bb-b*b/n))) / 1e8
}

func frames(src []float64, seed uint64, other bool) []byte {
	cam := vinyl.Cut(src, seed)
	cam.Second = other
	data := make([]byte, 0, len(src)/vinyl.Block*vinyl.Width*vinyl.Height)
	for i := range len(src) / vinyl.Block {
		data = append(data, cam.Frame(i).Pix...)
	}
	return data
}

func wav(x []float64) []byte {
	var out bytes.Buffer
	check(vinyl.WriteWAV(&out, x))
	return out.Bytes()
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func get[T any](v T, err error) T { check(err); return v }

// Use separate empty working directories. No composer path, fixture names
// or shared files pass between the two specialists.
func run(exe string, in []byte, args ...string) ([]byte, string, error) {
	dir, err := os.MkdirTemp("", "song-agent-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(dir)
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(in)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, strings.TrimSpace(stderr.String()), err
}

func playback(exe string, data []byte, pin string) []byte {
	out, msg, err := run(exe, data, "-pin", pin)
	if err != nil {
		log.Fatalf("playback failed %v %s", err, msg)
	}
	return out
}

func refused(exe string, data []byte, pin string) bool {
	out, msg, err := run(exe, data, "-pin", pin)
	return err != nil && len(out) == 0 && strings.Contains(msg, "store:")
}

func main() {
	organizer := flag.String("organize", "", "absolute path to organizer")
	player := flag.String("play", "", "absolute path to player")
	cli := flag.String("memoria", "", "absolute path to publisher")
	output := flag.String("out", "", "output directory")
	page := flag.String("html", "", "optional HTML template")
	flag.Parse()
	if !filepath.IsAbs(*organizer) || !filepath.IsAbs(*player) || !filepath.IsAbs(*cli) || *output == "" {
		log.Fatal("specify executable paths and output directory")
	}
	src := score.Original()
	video := frames(src, 1101, false)
	data, pin, err := run(*organizer, video, "-memoria", *cli)
	if err != nil {
		log.Fatalf("organization failed %v %s", err, pin)
	}
	audio := playback(*player, data, pin)
	observed := get(capture.Read(bytes.NewReader(video)))
	learned := get(ear.Hear(observed))
	nodes := get(graph.Decode(get(store.Load(data, pin))))
	events, ids, err := graph.Expand(nodes)
	check(err)
	if !bytes.Equal(wav(sound.Render(events)), audio) {
		log.Fatal("player output differs from decoded graph")
	}
	decoded := get(vinyl.ReadWAV(bytes.NewReader(audio)))
	r := report{Pin: pin, Bytes: len(data), Frames: len(video) / (vinyl.Width * vinyl.Height), Nodes: len(nodes), Order: ids, Repeat: recurring(nodes), Optical: corr(src, observed), Unshared: corr(src, sound.Render(learned)), Replay: corr(src, decoded), WAV: fmt.Sprintf("%x", sha256.Sum256(audio))}
	r.RejectEmpty = refused(*player, nil, pin)
	damaged := bytes.Clone(data)
	damaged[len(data)/2] ^= 1
	r.RejectDamage = refused(*player, damaged, pin)
	if !r.RejectEmpty || !r.RejectDamage {
		log.Fatal("invalid graph emitted sound or failed for the wrong reason")
	}
	for i, n := range nodes {
		switch n.Kind {
		case graph.Atom:
			r.Atoms++
		case graph.Mix:
			r.Mixes++
		case graph.Event:
			r.Unique++
		case graph.Join:
			r.Joins++
			nodes[i].A, nodes[i].B = n.B, n.A
		}
	}
	reverse, otherPin, err := store.Save(*cli, get(graph.Encode(nodes)))
	check(err)
	flipped := playback(*player, reverse, otherPin)
	r.Reverse = corr(src, get(vinyl.ReadWAV(bytes.NewReader(flipped))))
	second := func(song []float64) []float64 { return get(capture.Read(bytes.NewReader(frames(song, 2151, true)))) }
	r.Locate = cue.Study(decoded, second(src), second(vinyl.Song(29, 12)))
	write := func(name string, p []byte) { check(os.WriteFile(filepath.Join(*output, name), p, 0644)) }
	write("graph.json", data)
	write("results.json", append(get(json.MarshalIndent(r, "", "  ")), '\n'))
	write("playback.wav", audio)
	if *page != "" {
		export(get(os.ReadFile(*page)), write, r, events, audio, wav(src), flipped)
	}
}

type event struct {
	ID    int          `json:"id"`
	MS    int          `json:"ms"`
	Tones []sound.Tone `json:"tones"`
}
type track struct {
	Name string  `json:"name"`
	WAV  string  `json:"wav"`
	R    float64 `json:"r"`
}

func export(tmpl []byte, write func(string, []byte), r report, events []sound.Event, audio, original, flipped []byte) {
	var list []event
	for i, e := range events {
		list = append(list, event{r.Order[i], e.Blocks * 20, e.Tones})
	}
	uri := func(raw []byte) string { return "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(raw) }
	tracks := []track{{"Graph playback", uri(audio), r.Replay}, {"Original", uri(original), 1}, {"Reversed joins", uri(flipped), r.Reverse}}
	data := get(json.Marshal(map[string]any{"events": list, "tracks": tracks, "phrase": r.Repeat, "rooms": r.Nodes}))
	if bytes.Count(tmpl, []byte("__STUDY__")) != 1 {
		log.Fatal("missing HTML slot")
	}
	write("song-graph.html", bytes.Replace(tmpl, []byte("__STUDY__"), data, 1))
}
