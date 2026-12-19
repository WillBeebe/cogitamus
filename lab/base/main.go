// Command base serves only the frozen Base study, on loopback.
package main

import (
	"embed"
	"log"
	"net/http"
	"time"
)

//go:embed index.html *.json *.jsonl memoria
var files embed.FS

func main() {
	s := http.Server{Addr: "127.0.0.1:8199", Handler: http.FileServerFS(files), ReadHeaderTimeout: 5 * time.Second}
	log.Print("Cogitamus Base replay at http://127.0.0.1:8199/")
	log.Fatal(s.ListenAndServe())
}
