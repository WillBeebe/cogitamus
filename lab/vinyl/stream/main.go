// Command stream reads rectified silent gray8 frames and writes mono PCM16.
// The separate -simulate mode writes only frames, never samples or metadata.
package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "stream:", err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out, diag io.Writer) (err error) {
	flags := flag.NewFlagSet("stream", flag.ContinueOnError)
	flags.SetOutput(diag)
	flags.Usage = func() {
		fmt.Fprintln(diag, "stream: stdin gray8 640x80 at 50 fps -> stdout s16le mono at 16000 Hz")
		flags.PrintDefaults()
	}
	seed := flags.Float64("seed-y", 40, "target row in the center column, 0..79")
	shift := flags.Int("shift", 0, "sample offset within the overlap, -4..4")
	video := flags.String("video-out", "", "new raw gray8 file for frames with the trace overlaid")
	report := flags.String("report", "", "new JSON Lines file for per-block notes and tracking quality")
	sim := flags.Bool("simulate", false, "emit only silent simulated gray8 frames to stdout")
	wav := flags.String("wav", "", "PCM16 file to cut in -simulate mode (use - for stdin)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || !(*seed >= 0 && *seed < vinyl.Height) || *shift < -4 || *shift > 4 {
		return errors.New("expected no positional arguments, seed-y within frame and shift in -4..4")
	}
	if *sim {
		if *video != "" || *report != "" || *seed != 40 || *shift != 0 {
			return errors.New("-simulate accepts only -wav")
		}
		return simulate(*wav, in, out)
	}
	if *wav != "" {
		return errors.New("-wav is only allowed with -simulate")
	}
	if *video != "" && *video == *report {
		return errors.New("preview and report need separate files")
	}

	var preview io.Writer
	var log *json.Encoder
	for _, name := range []string{*video, *report} {
		if name == "" {
			continue
		}
		f, e := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, f.Close()) }()
		if name == *video {
			preview = f
		} else {
			log = json.NewEncoder(f)
		}
	}

	// Audio stays on the reader's clock. Independent sinks keep order and
	// exert backpressure when two frames behind. Drain before closing files.
	var overlay *sink[previewFrame]
	if preview != nil {
		overlay = startSink(func(frame previewFrame) error {
			for x, y := range frame.trace {
				frame.pixels[int(math.Round(y))*vinyl.Width+x] = 255
			}
			_, err := preview.Write(frame.pixels)
			return err
		})
		defer func() { err = errors.Join(err, overlay.finish()) }()
	}
	var notes *sink[noteFrame]
	if log != nil {
		notes = startSink(func(frame noteFrame) error {
			if frame.row.Played {
				frame.row.Note = vinyl.Note(frame.samples)
			}
			return log.Encode(frame.row)
		})
		defer func() { err = errors.Join(err, notes.finish()) }()
	}
	var reader vinyl.Reader
	img := image.NewGray(image.Rect(0, 0, vinyl.Width, vinyl.Height))
	var frames, tracked, played int
	for {
		if _, e := io.ReadFull(in, img.Pix); e != nil {
			if e == io.EOF && frames > 0 {
				break
			}
			return fmt.Errorf("frame %d: expected %d bytes: %w", frames, len(img.Pix), e)
		}
		reading, e := reader.Push(img, *seed)
		if e != nil {
			return e
		}
		if reading.Trace.Valid {
			tracked++
		}
		var pcm [2 * vinyl.Block]byte
		if reading.Valid {
			played++
			for i, sample := range reading.Samples(*shift) {
				v := int16(max(-32768, min(32767, math.Round(sample*32768))))
				binary.LittleEndian.PutUint16(pcm[2*i:], uint16(v))
			}
		}
		if _, e := out.Write(pcm[:]); e != nil {
			return e
		}
		if overlay != nil {
			overlay.send(previewFrame{slices.Clone(img.Pix), reading.Trace.Y})
		}
		if notes != nil {
			row := blockReport{
				Frame: frames, StartMS: frames * 1000 * vinyl.Block / vinyl.Rate,
				Tracked: reading.Trace.Valid, Contrast: reading.Trace.Confidence,
				Played: reading.Valid, Note: "—",
			}
			notes.send(noteFrame{row, reading.Samples(*shift)})
		}
		if (overlay != nil && overlay.failed()) || (notes != nil && notes.failed()) {
			return errors.New("stream output failed")
		}
		frames++
	}
	_, err = fmt.Fprintf(diag, "frames=%d tracked=%d played=%d silenced=%d\n", frames, tracked, played, frames-played)
	return err
}

type blockReport struct {
	Frame    int     `json:"frame"`
	StartMS  int     `json:"startMs"`
	Tracked  bool    `json:"tracked"`
	Contrast float64 `json:"contrast"`
	Played   bool    `json:"played"`
	Note     string  `json:"note"`
}

func simulate(name string, in io.Reader, out io.Writer) error {
	var song []float64
	if name == "" {
		song = vinyl.Song(23, 12)
	} else {
		if name != "-" {
			f, err := os.Open(name)
			if err != nil {
				return err
			}
			defer f.Close()
			in = f
		}
		var err error
		song, err = vinyl.ReadWAV(in)
		if err != nil {
			return err
		}
	}
	camera := vinyl.Cut(song, 23)
	for i := 0; i*vinyl.Block < len(song); i++ {
		if _, err := out.Write(camera.Frame(i).Pix); err != nil {
			return err
		}
	}
	return nil
}
