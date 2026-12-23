// Command pool replays a common sequence from cold state under seven codecs.
// Each line of stdout is a JSON report. The program never outputs raw IDs.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/living/fixture"
	"github.com/WillBeebe/cogitamus/lab/living/replay"
)

func main() {
	seconds := flag.Int("seconds", 20, "seconds per local clip")
	messages := flag.Int("messages", 1200, "messages per synthetic source")
	seed := flag.Uint64("seed", 7291, "evaluation fixture seed")
	reverse := flag.Bool("reverse", false, "reverse codec order as a timing control")
	tokens := flag.String("tokens", "", "optional JSON of unpadded text IDs by source")
	flag.Parse()
	if *messages < 0 || *messages > 100000 || *seconds < 1 || *seconds > 3600 {
		log.Fatal("invalid message count or duration")
	}
	windows, err := fixture.Load(flag.Args(), *seconds, *messages, *seed)
	if err != nil {
		log.Fatal(err)
	}
	if *tokens != "" {
		f, err := os.Open(*tokens)
		if err != nil {
			log.Fatal(err)
		}
		windows, err = fixture.Tokens(windows, f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	for i := 0; i < 7; i++ {
		j := i
		if *reverse {
			j = 6 - i
		}
		r, err := replay.Run(uint8(j), windows)
		if err != nil {
			log.Fatal(err)
		}
		if err = enc.Encode(r); err != nil {
			log.Fatal(err)
		}
		x := r.Overall
		fmt.Fprintf(os.Stderr, "%s %d packets  payload %d  signed %d  p95 %.3f ms  p99 %.3f ms  max %.3f ms  misses %d\n", r.Name, x.Windows, x.PayloadBytes, x.SignedBytes, x.P95MS, x.P99MS, x.MaxMS, x.Misses)
	}
}
