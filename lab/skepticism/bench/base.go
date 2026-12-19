package main

import (
	"encoding/json"
	"os"
)

// baseSource isolates the simulator. A block has 12 independent schedules
// of 8 teachers, with one known-load check per teacher every four rounds.
// Only the two paid measurements per round leave this command.
func baseSource() {
	out := json.NewEncoder(os.Stdout)
	emit := func(pool *bank, stage string, first int) {
		tapes := []string{}
		for i := range 12 {
			for _, tape := range collectPaid(schedule(pool, first+i, "partial")) {
				var bits []byte
				for _, bit := range tape {
					if bit {
						bits = append(bits, '1')
					} else {
						bits = append(bits, '0')
					}
				}
				tapes = append(tapes, string(bits))
			}
		}
		if err := out.Encode(map[string]any{"stage": stage, "tapes": tapes}); err != nil {
			panic(err)
		}
	}
	emit(prepare(13_170_000), "dev", 13_170_000)
	train := prepare(12_170_000)
	for i := range 8 {
		emit(train, "train", 12_170_000+12*i)
	}
}
