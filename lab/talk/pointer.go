package main

import (
	_ "embed"
	"encoding/json"

	"github.com/WillBeebe/cogitamus/teaching"
)

//go:embed pointer.json
var trained []byte

var reader teaching.Reader

func init() {
	var model struct {
		Weights []int32 `json:"weights"`
	}
	if err := json.Unmarshal(trained, &model); err != nil {
		panic(err)
	}
	r, err := teaching.NewReader(model.Weights)
	if err != nil {
		panic(err)
	}
	reader = r
}
