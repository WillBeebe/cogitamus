package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"
)

//go:embed index.html protocol.md strategy.md strategy-plan.md results.json matched.json handoffs.json strategy.json memoria/*/*.json
var replay embed.FS

func run(args []string) error {
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	switch {
	case len(args) == 1 && args[0] == "bench":
		return study(out)
	case len(args) == 1 && args[0] == "matched":
		return matchedStudy(out)
	case len(args) == 1 && args[0] == "strategy":
		return strategyStudy(out)
	case len(args) == 4 && args[0] == "record":
		if args[2] == "" || args[3] == "" {
			return errors.New("expected a Memoria executable and pool path")
		}
		lessons, err := record(args[1])
		if err != nil {
			return err
		}
		if err = audit(lessons, args[3], args[2]); err != nil {
			return err
		}
		return out.Encode(lessons)
	case len(args) == 3 && args[0] == "audit":
		raw, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		var lessons []json.RawMessage
		if err = json.Unmarshal(raw, &lessons); err != nil {
			return err
		}
		if err = audit(lessons, args[2], ""); err != nil {
			return err
		}
		fmt.Println("Matched 8 signed Fari lessons, ordered tasks and 8 Memoria rooms.")
		return nil
	case len(args) == 2 && args[0] == "replay":
		lessons, err := record(args[1])
		if err != nil {
			return err
		}
		if len(lessons) != generations {
			return errors.New("short replay")
		}
		fmt.Println("Eight fresh processes matched all 48 probes, forecasts and successors.")
		return nil
	case len(args) == 0:
		server := http.Server{Addr: "127.0.0.1:8201", Handler: http.FileServerFS(replay), ReadHeaderTimeout: 5 * time.Second}
		fmt.Fprintln(os.Stderr, "Learning to learn at http://127.0.0.1:8201/")
		return server.ListenAndServe()
	}
	return errors.New("usage: go run ./lab/metalearn [bench | matched | strategy | record PEER MEMORIA NEW_POOL | audit FILE POOL | replay PEER]")
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
