// Package fixture arranges independent, repeatable observation streams for
// comparing codecs. Extraction and scheduling happen before any timing.
package fixture

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/lab/living/inputs"
	"github.com/WillBeebe/cogitamus/lab/living/senses"
)

// Window retains the exact original eight-position observations.
type Window struct {
	Kind string
	IDs  []uint32
}

type event struct {
	tick int64
	data Window
}

// decode pipes raw observations directly to a synchronous extractor. It
// closes the pipe even when extraction stops before the process finishes.
func decode(path string, seconds int, video bool, consume func(io.Reader) error) error {
	file, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("fixture: expected local media file")
	}
	args := []string{"-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file,pipe", "-i", file, "-t", strconv.Itoa(seconds)}
	if video {
		args = append(args, "-map", "0:v:0", "-an", "-vf", "fps=30,scale=1280:720:out_range=tv:out_color_matrix=bt709,format=yuv420p", "-pix_fmt", "yuv420p", "-color_range", "tv", "-colorspace", "bt709", "-f", "rawvideo", "pipe:1")
	} else {
		args = append(args, "-map", "0:a:0", "-vn", "-ar", "44100", "-ac", "2", "-c:a", "pcm_f32le", "-f", "f32le", "pipe:1")
	}
	cmd := exec.Command("ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		pipe.Close()
		return err
	}
	readErr := consume(pipe)
	pipe.Close()
	if err = cmd.Wait(); err != nil {
		return fmt.Errorf("fixture: ffmpeg %w: %.1024s", err, stderr.String())
	}
	return readErr
}

func media(paths []string, seconds int) ([]event, int64, error) {
	// The frozen packet.tokens in lab/base/lesson.json.
	model, err := base.Decode([]uint16{529, 1, 4, 695, 117, 980, 26})
	if err != nil {
		return nil, 0, err
	}
	var events []event
	var offset int64
	for _, path := range paths {
		var audio, video, tick int64
		emit := func(kind string, ids []uint32) error {
			switch kind {
			case "audio":
				tick = audio * 512
				audio++
			case "video":
				tick = video * (44100 / 30)
				video++
			}
			events = append(events, event{offset + tick, Window{kind, ids}})
			return nil
		}
		if err := decode(path, seconds, false, func(r io.Reader) error { return senses.Audio(r, model, emit) }); err != nil {
			return nil, 0, fmt.Errorf("audio: %w", err)
		}
		if err := decode(path, seconds, true, func(r io.Reader) error { return senses.Video(r, model, emit) }); err != nil {
			return nil, 0, fmt.Errorf("video: %w", err)
		}
		if audio == 0 || video == 0 {
			return nil, 0, errors.New("fixture: empty recording")
		}
		offset += max(audio*512, video*(44100/30))
	}
	return events, offset, nil
}

// Load creates messages per synthetic kind across the whole replay. Each
// supplied local file contributes audio and video for the requested duration.
// With no paths the replay uses only synthetic text and needs no FFmpeg.
func Load(paths []string, seconds int, messages int, seed uint64) ([]Window, error) {
	if messages < 0 || (len(paths) > 0 && seconds < 1) || (len(paths) == 0 && messages == 0) {
		return nil, errors.New("fixture: select positive duration for media or positive message count for text")
	}
	events, duration, err := media(paths, seconds)
	if err != nil {
		return nil, err
	}
	// Times are relative replay priorities. Keep both tracks aligned and
	// maintain every pair/triplet even across a shift in topic.
	if duration > 0 {
		for i := range events {
			events[i].tick += duration / 2
		}
		duration *= 2
	} else {
		duration = 1000000
	}
	add := func(kind string, lines []string, lo, hi int64) {
		for i, s := range lines {
			t := duration*lo/100 + duration*(hi-lo)*int64(i)/(100*int64(len(lines)))
			events = append(events, event{t, Window{kind, inputs.Literal(s)}})
		}
	}
	dialogue := inputs.Messages("dialogue", seed, messages)
	split := (messages + 1) / 2
	add("dialogue", dialogue[:split], 0, 27)
	end, start := int64(46), int64(54)
	if len(paths) == 0 {
		end, start = 57, 43
	}
	add("routing", inputs.Messages("routing", seed+1, messages), 14, end)
	add("captions", inputs.Messages("captions", seed+2, messages), start, 87)
	add("dialogue", dialogue[split:], 74, 100)
	slices.SortStableFunc(events, func(a, b event) int {
		if a.tick < b.tick {
			return -1
		}
		if a.tick > b.tick {
			return 1
		}
		return 0
	})
	out := make([]Window, len(events))
	for i, e := range events {
		out[i] = e.data
	}
	return out, nil
}
