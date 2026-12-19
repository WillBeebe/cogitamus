package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

//go:embed index.html protocol.md results.json handoffs.json diagnostic.json memoria/*/*.json
var replay embed.FS

// verify reconstructs the first, preselected family. A replay uses pinned
// counts only. A fresh run publishes the twelve measurements to each room.
func verify(lessons []json.RawMessage, pool, exe string) error {
	if len(lessons) != generations {
		return errors.New("expected one signed lesson per generation")
	}
	var trace [generations]chapter
	train(newFactory(conditions[0], 0), atlas, nil, &trace)
	prior := c.Uniform()
	for i, ch := range trace {
		var counts memoria.Counts
		var err error
		if exe != "" {
			events := make([]memoria.Event, len(ch.Steps))
			for j, s := range ch.Steps {
				events[j] = s.Event
			}
			var id string
			id, counts, err = memoria.PublishEvents(exe, pool, ch.Room, "", 0, events)
			if err == nil && id != ch.Pin {
				return errors.New("wrong Memoria publication")
			}
		} else {
			counts, err = memoria.ReadEvents(pool, ch.Room, ch.Pin)
		}
		if err != nil {
			return err
		}
		expected, err := c.Consolidate(prior, counts)
		if err != nil {
			return err
		}
		t, err := handoff.Open(lessons[i])
		if err != nil {
			return err
		}
		prior, err = c.Decode(t)
		if err != nil {
			return err
		}
		if prior != expected || prior != ch.After {
			return fmt.Errorf("generation %d disagrees with measured evidence", i+1)
		}
	}
	return nil
}

func run(args []string) error {
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	switch {
	case len(args) == 1 && args[0] == "bench":
		return study(out)
	case len(args) == 1 && args[0] == "diagnose":
		return diagnose(out)
	case len(args) == 4 && args[0] == "record":
		if args[2] == "" || args[3] == "" {
			return errors.New("record requires a Memoria executable and a pool path")
		}
		lessons, err := record(args[1])
		if err != nil {
			return err
		}
		if err = verify(lessons, args[3], args[2]); err != nil {
			return err
		}
		return out.Encode(lessons)
	case len(args) == 3 && args[0] == "audit":
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		var lessons []json.RawMessage
		if err = json.Unmarshal(data, &lessons); err != nil {
			return err
		}
		if err = verify(lessons, args[2], ""); err != nil {
			return err
		}
		fmt.Println("Verified 8 signed handoffs and 96 observations from the pinned Memoria rooms.")
		return nil
	case len(args) == 2 && args[0] == "replay":
		lessons, err := record(args[1])
		if err != nil {
			return err
		}
		if len(lessons) != generations {
			return errors.New("short replay")
		}
		fmt.Println("Matched every experiment, forecast and lesson across 8 fresh workers.")
		return nil
	case len(args) == 0:
		s := http.Server{Addr: "127.0.0.1:8200", Handler: http.FileServerFS(replay), ReadHeaderTimeout: 5 * time.Second}
		fmt.Fprintln(os.Stderr, "Curriculum replay at http://127.0.0.1:8200/")
		return s.ListenAndServe()
	}
	return errors.New("usage: go run ./lab/curriculum [bench | diagnose | record PEER MEMORIA NEW_POOL | audit FILE POOL | replay PEER]")
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
