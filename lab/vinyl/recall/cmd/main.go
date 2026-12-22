package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/recall"
)

func main() {
	pool := flag.String("pool", "lab/vinyl/recall/memoria", "Memoria directory")
	cli := flag.String("publish", "", "native Memoria executable for a fresh publication")
	play := flag.String("play", "", "render a or b as WAV on stdout")
	flag.Parse()
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if *cli != "" {
		catalog, err := recall.Publish(*cli, *pool)
		check(err)
		check(out.Encode(catalog))
		return
	}
	raw, err := os.ReadFile(filepath.Join(*pool, "pins.json"))
	check(err)
	var catalog recall.Catalog
	check(json.Unmarshal(raw, &catalog))
	switch *play {
	case "a", "b":
		song, err := recall.Load(*pool, *play, catalog[(*play)[0]-'a'])
		check(err)
		check(vinyl.WriteWAV(os.Stdout, song.Play()))
	case "":
		results, err := recall.Study(*pool, catalog)
		check(err)
		check(out.Encode(results))
	default:
		log.Fatal("choose a or b")
	}
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
