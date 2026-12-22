// Command listen replays the optical listening study entirely on the local host.
package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

//go:embed index.html
var page []byte

func main() {
	log.SetFlags(0)
	bench := flag.Bool("bench", false, "recompute and print all experimental conditions")
	publish := flag.String("publish", "", "native Memoria executable to write a fresh practice snapshot")
	pool := flag.String("pool", "lab/vinyl/memoria", "directory containing the practice room")
	export := flag.Bool("export", false, "write the self-contained replay HTML to stdout")
	wav := flag.String("wav", "", "cut a local 1–60 second mono or stereo PCM16 WAV for the replay")
	flag.Parse()
	if flag.NArg() != 0 || (*bench && (*wav != "" || *export)) {
		flag.Usage()
		os.Exit(2)
	}
	events, err := vinyl.Practice()
	check(err)
	counts, err := memoria.Events(events)
	check(err)
	pin, err := memoria.PinEvents(vinyl.Room, "", counts)
	check(err)
	if *publish != "" {
		_, _, err = memoria.PublishEvents(*publish, *pool, vinyl.Room, "", 0, events)
		check(err)
	}
	saved, err := memoria.ReadEvents(*pool, vinyl.Room, pin)
	check(err)
	l, err := vinyl.Learn(saved)
	check(err)
	if *bench {
		report, err := vinyl.Study(l)
		check(err)
		out := json.NewEncoder(os.Stdout)
		out.SetIndent("", "  ")
		check(out.Encode(report))
		return
	}
	song := vinyl.Song(2, 12)
	if *wav != "" {
		f, err := os.Open(*wav)
		check(err)
		song, err = vinyl.ReadWAV(f)
		f.Close()
		check(err)
	}
	data, err := vinyl.Replay(song, l, *wav != "")
	check(err)
	payload, err := json.Marshal(data)
	check(err)
	doc := bytes.Replace(page, []byte("/*REPLAY*/null"), payload, 1)
	trials, err := comparisons()
	check(err)
	doc = bytes.Replace(doc, []byte("/*TRIALS*/null"), trials, 1)
	if *export {
		_, err = os.Stdout.Write(doc)
		check(err)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(doc)
	})
	addr := "127.0.0.1:8202"
	fmt.Fprintln(os.Stderr, "Optical Listening at http://"+addr+"/")
	server := http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(server.ListenAndServe())
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
