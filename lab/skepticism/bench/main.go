// Command bench compares audit policies on paired simulated teachers.
package main

import (
	"encoding/json"
	"flag"
	"os"

	cb "github.com/WillBeebe/cogitamus/base"
)

func fixture(e *episode) map[string]any {
	var rounds []inputs
	for i := range e {
		rounds = append(rounds, e[i].inputs)
	}
	return map[string]any{"rounds": rounds}
}

func main() {
	packet := flag.String("base-retention", "", "evaluate a signed lesson against fresh instrument schedules")
	source := flag.Bool("base-source", false, "emit purchased readings for Cogitamus Base")
	f := flag.Bool("fixture", false, "export the public lessons and separate scale tape")
	h := flag.Bool("holdout", false, "use a second disjoint pool and new schedules")
	recent := flag.Bool("recency", false, "test a four-check memory on a third pool")
	forget := flag.Bool("forgetting", false, "compare memory policies on identical purchased samples")
	transfer := flag.Bool("dynamics", false, "learn temporal structure from purchased disagreements")
	flag.Parse()
	if *packet != "" {
		if flag.NFlag() != 1 || flag.NArg() != 0 {
			flag.Usage()
			os.Exit(2)
		}
		_, m, err := cb.Replay(os.Stdin, *packet)
		if err != nil {
			panic(err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(baseRetention(m)); err != nil {
			panic(err)
		}
		return
	}
	if *source {
		if flag.NFlag() != 1 || flag.NArg() != 0 {
			flag.Usage()
			os.Exit(2)
		}
		baseSource()
		return
	}
	if *transfer && (!*forget || *f || *h) || *h && *f || *recent && (*h || *f || *forget) || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	first := base
	if *h {
		first = fresh
	}
	if *recent {
		first = recencySeed
	}
	if *forget {
		first = forgetBase
		if *h {
			first = forgetFresh
		}
	}
	b := prepare(first)
	var result any
	if *transfer {
		result = dynamicsStudy(b)
	} else if *forget && *f {
		result = fixture(schedule(b, first, "partial"))
	} else if *forget {
		result = forgetStudy(b, first)
	} else if *f {
		result = fixture(schedule(b, first, "stable"))
	} else if *recent {
		result = recency(b)
	} else {
		result = benchmark(b, first)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(result); err != nil {
		panic(err)
	}
}
