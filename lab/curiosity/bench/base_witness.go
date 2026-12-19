package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/base"
)

// The witness owns all four potential answers. A separate executable sees
// only the signed initial lesson, four public options and one feedback bit.
// Calls can use a local binary or a wrapper for a second machine.
func witness(lesson, peer string, out io.Writer) error {
	raw, err := os.ReadFile(lesson)
	if err != nil {
		return err
	}
	model, err := base.Receive(raw)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	child := exec.CommandContext(ctx, peer, "ask", "-")
	child.Stderr = os.Stderr
	in, err := child.StdinPipe()
	if err != nil {
		return err
	}
	pipe, err := child.StdoutPipe()
	if err != nil {
		return err
	}
	if err = child.Start(); err != nil {
		return err
	}
	defer func() {
		if child.ProcessState == nil {
			cancel()
			_ = child.Wait()
		}
	}()
	enc, dec := json.NewEncoder(in), json.NewDecoder(pipe)
	dec.DisallowUnknownFields()
	if err = enc.Encode(json.RawMessage(raw)); err != nil {
		return err
	}
	local := model.New()
	cases := dialogue(targetPanels[0], 0)
	record := json.NewEncoder(out)
	for i := range cases {
		x := &cases[i]
		if err = enc.Encode(x.options); err != nil {
			return err
		}
		var reply struct {
			Turn        int     `json:"turn"`
			Index       *int    `json:"index"`
			Role        string  `json:"role"`
			Question    string  `json:"question"`
			Probability float64 `json:"probability"`
		}
		if err = dec.Decode(&reply); err != nil {
			return err
		}
		j := local.Ask(x.options[:], i+1)
		o := x.options[j]
		expected := fmt.Sprintf("Who is %s’s %s?", strings.ToUpper(o.Actor[:1])+o.Actor[1:], o.Role)
		if reply.Turn != i+1 || reply.Index == nil || *reply.Index != j || reply.Role != o.Role || reply.Question != expected || reply.Probability != local.Forecast(o.Role, i+1) {
			return fmt.Errorf("unexpected peer decision on turn %d", i+1)
		}
		hit := x.replies[j] != ""
		if err = enc.Encode(hit); err != nil {
			return err
		}
		if err = local.Observe(o.Role, i+1, hit); err != nil {
			return err
		}
		if err = record.Encode(map[string]any{"choice": reply, "usable": hit}); err != nil {
			return err
		}
	}
	if err = in.Close(); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("unexpected trailing peer response")
	}
	return child.Wait()
}
