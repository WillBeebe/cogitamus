// Command enroll prints the pins for a fresh publication of the performance.
package main

import (
	"encoding/json"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: enroll MEMORIA_EXECUTABLE FRESH_POOL")
	}
	pins, err := score.Publish(os.Args[1], os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(pins); err != nil {
		log.Fatal(err)
	}
}
