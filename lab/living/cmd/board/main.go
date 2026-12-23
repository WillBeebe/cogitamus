// Command board writes training measurements to a new local Memoria room.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/living/evidence"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: MEMORIA=/path/to/memoria board NEW_POOL")
	}
	events, err := evidence.Training()
	if err != nil {
		log.Fatal(err)
	}
	pin, err := evidence.Save(os.Getenv("MEMORIA"), os.Args[1], events)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(pin)
}
