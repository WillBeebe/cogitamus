// This fixture generator runs only on the simulator host. It is not linked
// into the learner or any of the witnesses.
package main

import (
	"encoding/json"
	"github.com/WillBeebe/cogitamus/lab/trust/trial"
	"os"
)

func main() {
	if err := json.NewEncoder(os.Stdout).Encode(trial.New(90001, "mixed", 80, 80)); err != nil {
		panic(err)
	}
}
