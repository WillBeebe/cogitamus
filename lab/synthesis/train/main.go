// Command train writes the learned Fari token distributions to stdout.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/synthesis"
)

const room = "fari-name-context-v1"

// Profile the observed context available for each name in both directions.
// The room keeps only aggregate evidence of branching and repeated pairs.
func profile(m synthesis.Model) []memoria.Event {
	type neighbors struct{ distinct, repeated int }
	graph := map[string][2]neighbors{}
	for before, row := range m.Next {
		for after, count := range row {
			for direction, word := range [2]string{before, after} {
				n := graph[word]
				n[direction].distinct++
				if count >= 2 {
					n[direction].repeated++
				}
				graph[word] = n
			}
		}
	}
	var events []memoria.Event
	for _, word := range slices.Sorted(maps.Keys(m.Names)) {
		for x, n := range graph[word] {
			for y, hit := range [2]bool{n.distinct >= 2, n.repeated > 0} {
				e := memoria.Event{X: x, Y: y}
				if hit {
					e.Bit = 1
				}
				events = append(events, e)
			}
		}
	}
	return events
}

func main() {
	examples := flag.String("examples", "../fari/examples", "root of the public Fari example corpus")
	manifest := flag.String("manifest", "", "restrict training to these relative example paths, one per line")
	pool := flag.String("pool", "", "verify the training profile in this Memoria pool")
	publish := flag.String("publish", "", "native Memoria executable to initialize a fresh pool")
	flag.Parse()
	log.SetFlags(0)
	if flag.NArg() != 0 || (*publish != "" && *pool == "") {
		flag.Usage()
		os.Exit(2)
	}
	var paths []string
	if *manifest != "" {
		data, err := os.ReadFile(*manifest)
		if err != nil {
			log.Fatal(err)
		}
		paths = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	}
	m, err := synthesis.FitFiles(os.DirFS(*examples), paths)
	if err != nil {
		log.Fatal(err)
	}
	if *pool != "" {
		events := profile(m)
		counts, err := memoria.Events(events)
		if err != nil {
			log.Fatal(err)
		}
		pin, err := memoria.PinEvents(room, "", counts)
		if err != nil {
			log.Fatal(err)
		}
		if *publish != "" {
			if _, _, err := memoria.PublishEvents(*publish, *pool, room, "", 0, events); err != nil {
				log.Fatal(err)
			}
		}
		if _, err := memoria.ReadEvents(*pool, room, pin); err != nil {
			log.Fatal(err)
		}
	}
	out := json.NewEncoder(os.Stdout)
	out.SetEscapeHTML(false)
	if err := out.Encode(m); err != nil {
		log.Fatal(err)
	}
}
