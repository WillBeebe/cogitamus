package channels

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestLockedProfile(t *testing.T) {
	c := Production()
	names := [Count]string{"dialogue", "routing", "captions", "audio", "noise", "video", "motion", "still"}
	kinds := [Count]string{"Utf8", "Utf8", "Utf8", "PCM", "PCM", "Video", "Video", "Image"}
	words := [Count]int{0, 0, 0, 1, 1, 144, 1, 144}
	maxInputs := [Count]int{65536, 16384, 16384, 16384, 16384, 1382400, 1382400, 1382400}
	policies := [Count]string{"reliable", "reliable", "reliable", "audio_gap", "audio_gap", "video_discard", "video_discard", "still_retry"}
	goals := [Count]int{11, 11, 11, 11, 11, 25, 11, 25}
	limits := DefaultInputLimits()
	for d := range Count {
		v := c.Sources[d]
		if !v.Enabled || v.Name != names[d] || v.Input != kinds[d] || v.Words != words[d] ||
			v.MaxInput != maxInputs[d] || v.Backpressure != policies[d] || v.GoalMS != goals[d] {
			t.Fatal(v)
		}
		if limits[d] != maxInputs[d] || ProcessingGoalFor(d) != time.Duration(goals[d])*time.Millisecond {
			t.Fatalf("wired source %d limits=%d goal=%v", d, limits[d], ProcessingGoalFor(d))
		}
	}
	if c.State != "locked_production_target" || c.Version != 2 || c.Target != (Features{true, true, true, true, true, true, true}) {
		t.Fatal(c.Version, c.Target)
	}
	v := c.Vocabulary
	if v.Slots != 200000 || v.CrossSource || !v.Forecast || v.Admission != "repeat" || v.Explore != 64 || v.Fingerprints != 16384 || v.Reference != 4 || !slices.Equal(v.Lengths, []int{2, 3, 4, 6, 8}) {
		t.Fatal(v)
	}
	if c.Scheduling.Workers != 1 || c.Scheduling.Burst != 2 || c.Scheduling.GoalMS != 11 || c.Scheduling.MaxInput != 1280*720*3/2 ||
		c.Transport.MaxIDs != 1152 || c.Transport.MaxPayload != 4096 || !c.Transport.Ordered || !c.Transport.Direct ||
		c.Transport.Rotate != 64 || c.Transport.MaxBlock != 2048 ||
		c.Transport.EnvelopeVersion != 2 || c.Transport.MinEnvelope != 1 || c.Transport.RetransmitWindow != 128 {
		t.Fatal("scheduling or transport drift", c.Transport)
	}
	if !c.Media.Preserve || c.Media.Fallback != "original" || c.Media.Hop != 512 || c.Media.Rate != 44100 || c.Media.Window != 2048 ||
		c.Media.AudioMode != "causal" || c.Media.Width != 1280 || c.Media.Height != 720 {
		t.Fatal(c.Media)
	}
	ag := c.Media.AudioGuards
	if !ag.RequireQuietRef || ag.MinClipLevel != 0.25 || ag.RailClipLevel != 0.995 || ag.MaxClipRun != 48 ||
		ag.MaxRepairBoost != 0.5 || ag.MaxOutputPeak != 1.5 || ag.MaxBlockGainDB != 6.0 ||
		ag.MinSpectralGainDB != -18.0 || ag.MaxGainStepDB != 3.0 || ag.OverSubtraction != 1.5 || ag.TruePeakCeilingDB != -1.0 {
		t.Fatal(ag)
	}
	vg := c.Media.VideoGuards
	if vg.SpatialStrength != 0.14 || vg.TemporalStrength != 0.25 || vg.MaxPixelDelta != 4 ||
		vg.MaxMeanLumaBias != 0.5 || !vg.PreserveChroma || vg.SceneCutMovedFrac != 0.4 || vg.SceneCutMAD != 28.0 {
		t.Fatal(vg)
	}
	c.Sources[0].Enabled = false
	if !Production().Sources[0].Enabled {
		t.Fatal("modified another session")
	}
	f := c.Target.Disable(Features{Packing: true})
	if f.Living || f.Shared || f.Redistribute || f.Packing || !f.Restore || !f.Enhance {
		t.Fatal(f)
	}
	f = c.Target.Disable(Features{Redistribute: true, Enhance: true})
	if f.Shared || f.Redistribute || f.Enhance || !f.Packing || !f.Living || !f.Restore {
		t.Fatal(f)
	}
}

func workers() [Count]Analyze {
	var a [Count]Analyze
	c := Production()
	for d := range Count {
		a[d] = func(_ context.Context, f Frame) ([]uint32, error) {
			ids := make([]uint32, max(1, c.Sources[d].Words)*8)
			ids[0] = uint32(f.Data[0])
			return ids, nil
		}
	}
	return a
}
func frame(d Domain, n uint64) Frame { return Frame{Domain: d, Seq: n, Data: []byte{42}} }

func TestIsolationAndBackpressure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a := workers()
	started, release := make(chan struct{}), make(chan struct{})
	orig := a[Video]
	a[Video] = func(ctx context.Context, f Frame) ([]uint32, error) {
		if f.Seq == 0 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return orig(ctx, f)
	}
	results := make(chan Result, 8)
	s, err := Start(ctx, a, func(_ context.Context, r Result) error { results <- r; return nil })
	if err != nil {
		t.Fatal(err)
	}
	f := frame(Video, 0)
	if err = s.Submit(f); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	f.Data[0] = 1
	if s.Submit(f) != ErrOrder || s.Submit(frame(Video, 1)) != nil || s.Submit(frame(Video, 2)) != nil || s.Submit(frame(Video, 3)) != ErrFull {
		t.Fatal("video queue bounds")
	}
	if err = s.Submit(frame(Audio, 0)); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-results:
		if r.Domain != Audio || r.Err != nil {
			t.Fatal("audio stalled")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	close(release)
	s.Close()
	if err = s.Wait(); err != nil {
		t.Fatal(err)
	}
	if s.Submit(frame(Video, 4)) != ErrClosed || len(results) != 3 {
		t.Fatal("drain")
	}
	for i := range 3 {
		r := <-results
		if r.Seq != uint64(i) || r.Err != nil || r.IDs[0] != 42 {
			t.Fatal("data alias or reordering")
		}
	}
}

func TestInvalidAndLate(t *testing.T) {
	a := workers()
	a[Noise] = func(context.Context, Frame) ([]uint32, error) { return []uint32{1}, nil }
	a[Audio] = func(context.Context, Frame) ([]uint32, error) { return []uint32{1000000, 0, 0, 0, 0, 0, 0, 0}, nil }
	got := map[Domain]error{}
	s, err := Start(t.Context(), a, func(_ context.Context, r Result) error {
		if len(r.IDs) != 0 {
			return errors.New("forwarded invalid result")
		}
		got[r.Domain] = r.Err
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Submit(frame(Count, 0)) != ErrInput || s.Submit(Frame{}) != ErrInput {
		t.Fatal("invalid frame")
	}
	for _, d := range []Domain{Noise, Audio, Video} {
		f := frame(d, 0)
		if d == Video {
			f.Deadline = time.Now().Add(-time.Second)
		}
		if err = s.Submit(f); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if err = s.Wait(); err != nil || got[Noise] != ErrOutput || got[Audio] != ErrOutput || got[Video] != context.DeadlineExceeded {
		t.Fatal(err, got)
	}
}

func TestFairness(t *testing.T) {
	var a arbiter
	a.heads[Still] = &Result{Domain: Still}
	for i := range 24 {
		for d := range Still {
			a.heads[d] = &Result{Domain: d, Deadline: time.Unix(0, 1)}
		}
		if a.next(2).Domain == Still {
			return
		}
		if i == 23 {
			t.Fatal("deadline burst starved stills")
		}
	}
}

func TestCommitFailureCancelsWorkers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a := workers()
	started := make(chan struct{})
	a[Still] = func(ctx context.Context, _ Frame) ([]uint32, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	stop := errors.New("stop epoch")
	s, err := Start(ctx, a, func(context.Context, Result) error { return stop })
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Submit(frame(Still, 0)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err = s.Submit(frame(Routing, 0)); err != nil {
		t.Fatal(err)
	}
	if err = s.Wait(); !errors.Is(err, stop) {
		t.Fatal(err)
	}
}

func TestConcurrentDrain(t *testing.T) {
	var counts [Count]int
	s, err := Start(t.Context(), workers(), func(_ context.Context, r Result) error {
		if r.Err != nil || r.Seq != uint64(counts[r.Domain]) {
			return errors.New("out of order")
		}
		counts[r.Domain]++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for d := range Count {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2 {
				if err := s.Submit(frame(d, uint64(i))); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	s.Close()
	if err = s.Wait(); err != nil {
		t.Fatal(err)
	}
	for _, n := range counts {
		if n != 2 {
			t.Fatal(counts)
		}
	}
}
