// Command cogitamus trains a Base lineage or runs a new conversation.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/handoff"
	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

func save(dir string, g base.Generation) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	name := filepath.Join(dir, g.Pin+".json")
	if raw, err := os.ReadFile(name); err == nil {
		model, err := base.Receive(raw)
		if err != nil || model != g.Incumbent {
			return errors.New("existing lesson disagrees with lineage")
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	packet, err := handoff.Seal(g.Incumbent.Tokens())
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".lesson-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(packet, '\n'))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), name)
}

func train(args []string) error {
	flags := flag.NewFlagSet("train", flag.ContinueOnError)
	dir := flags.String("pool", "", "Memoria directory, read-only unless -memoria is set")
	exe := flags.String("memoria", "", "native Memoria publisher executable")
	lessons := flags.String("lessons", "", "publish each promoted Fari model here")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("train expects its blocks on stdin")
	}
	e := json.NewEncoder(os.Stdout)
	return base.Train(os.Stdin, *dir, *exe, func(g base.Generation) error {
		if *lessons != "" && (g.Accepted || g.Number == 1) {
			if err := save(*lessons, g); err != nil {
				return err
			}
		}
		return e.Encode(g)
	})
}

// Read a public list of options, commit the chosen question, then read
// exactly one feedback bit. A fresh process has no previous witness history.
func ask(path string, r io.Reader, w io.Writer) error {
	return converse(path, r, w, false)
}
func converse(path string, r io.Reader, w io.Writer, adapt bool) error {
	d, e := json.NewDecoder(r), json.NewEncoder(w)
	d.DisallowUnknownFields()
	var raw json.RawMessage
	var err error
	if path == "-" {
		err = d.Decode(&raw)
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return err
	}
	model, err := base.Receive(raw)
	if err != nil {
		return err
	}
	mind := model.New()
	if adapt {
		mind = model.Adapt()
	}

	for turn := 1; ; turn++ {
		var options []c.Option
		if err := d.Decode(&options); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		roles := map[string]bool{}
		for _, o := range options {
			if strings.TrimSpace(o.Actor) == "" || strings.TrimSpace(o.Role) == "" || roles[o.Role] || len(o.Names) < 2 {
				return errors.New("expected an actor, a unique role and at least two candidate names")
			}
			roles[o.Role] = true
			names := map[string]bool{}
			for _, name := range o.Names {
				name = strings.TrimSpace(name)
				if name == "" || names[name] {
					return errors.New("expected distinct, nonempty candidate names")
				}
				names[name] = true
			}
		}
		i := mind.Ask(options, turn)
		if i < 0 {
			return errors.New("ask requires a role with two or more possible names")
		}
		o := options[i]

		actor := []rune(o.Actor)
		if err := e.Encode(map[string]any{"turn": turn, "index": i, "role": o.Role, "question": fmt.Sprintf("Who is %s’s %s?", string(unicode.ToUpper(actor[0]))+string(actor[1:]), o.Role), "probability": mind.Forecast(o.Role, turn)}); err != nil {
			return err
		}
		var hit *bool
		if err := d.Decode(&hit); err != nil || hit == nil {
			return errors.New("expected true or false for the selected question")
		}
		if err := mind.Observe(o.Role, turn, *hit); err != nil {
			return err
		}
	}
}

func run(args []string) error {
	if len(args) == 2 && (args[0] == "spectral" || args[0] == "picture" || args[0] == "picture-filter") {
		return media(args[0], args[1], os.Stdin, os.Stdout)
	}
	if len(args) == 1 && args[0] == "apprentice" {
		return apprentice(os.Stdin, os.Stdout)
	}
	if len(args) == 1 && args[0] == "practice" {
		return practice(os.Stdin, os.Stdout)
	}
	if len(args) > 0 && args[0] == "train" {
		return train(args[1:])
	}
	if len(args) == 3 && args[0] == "ask" && args[1] == "-adapt" {
		return converse(args[2], os.Stdin, os.Stdout, true)
	}
	if len(args) == 2 && args[0] == "ask" {
		return ask(args[1], os.Stdin, os.Stdout)
	}
	return errors.New("usage: cogitamus train [-pool DIR] [-memoria PATH] [-lessons DIR] | cogitamus ask [-adapt] LESSON.json|- | cogitamus practice | cogitamus apprentice | cogitamus {spectral|picture|picture-filter} LESSON.json")
}
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
