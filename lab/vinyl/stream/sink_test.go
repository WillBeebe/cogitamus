package main

import (
	"errors"
	"testing"
)

func TestSinkFailure(t *testing.T) {
	want := errors.New("stopped")
	entered, release := make(chan struct{}), make(chan struct{})
	s := startSink(func(i int) error {
		if i != 0 {
			t.Error("wrote past error")
		}
		close(entered)
		<-release
		return want
	})
	s.send(0)
	<-entered
	s.send(1)
	s.send(2)
	if len(s.pending) != 2 || cap(s.pending) != 2 {
		t.Fatal("unbounded queue")
	}
	close(release)
	s.send(3)
	if !s.failed() || s.finish() != want {
		t.Fatal("lost sink failure")
	}
}
