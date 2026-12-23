package verify_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/channels/text"
	"github.com/WillBeebe/cogitamus/base/channels/verify"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/cogitamus/media/audio"
	"github.com/WillBeebe/cogitamus/media/picture"
)

func BenchmarkEightChannelProfiles(b *testing.B) {
	ctx := context.Background()
	w := verify.DefaultWorkload(2)

	// Compute fixed Profile 0 baseline once for ratio reporting.
	mask0, err := verify.ProfileDisableMask(codec.ProfileFixed)
	if err != nil {
		b.Fatal(err)
	}
	mask0.Async = true
	basePeer, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{Epoch: 1, Disable: mask0})
	if err != nil {
		b.Fatal(err)
	}
	baseRep, err := basePeer.RunWorkloadOrdered(ctx, w)
	if err != nil {
		b.Fatal(err)
	}

	profiles := []uint8{
		codec.ProfileFixed,
		codec.ProfilePacked,
		codec.ProfileSharedGated,
		codec.ProfileEqualGated,
	}
	for _, prof := range profiles {
		b.Run(fmt.Sprintf("profile_%d_%s", prof, codec.ProfileName(prof)), func(b *testing.B) {
			mask, err := verify.ProfileDisableMask(prof)
			if err != nil {
				b.Fatal(err)
			}
			mask.Async = true
			var lastRep verify.ProfileReport
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				peer, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{Epoch: 1, Disable: mask})
				if err != nil {
					b.Fatal(err)
				}
				rep, err := peer.RunWorkloadOrdered(ctx, w)
				if err != nil {
					b.Fatal(err)
				}
				lastRep = rep
			}
			b.StopTimer()
			if lastRep.Windows > 0 {
				b.ReportMetric(float64(lastRep.SignedBytes)/float64(lastRep.Windows), "wire_B/win")
			}
			if baseRep.SignedBytes > 0 {
				b.ReportMetric(float64(lastRep.SignedBytes)/float64(baseRep.SignedBytes), "ratio_vs_p0")
			}
			b.ReportMetric(float64(lastRep.PoolMemoryBytes)/(1024*1024), "pool_MiB")
		})
	}
}

func BenchmarkAudioCausalHop(b *testing.B) {
	ctx := context.Background()
	w := verify.DefaultWorkload(2)
	pipe, err := audio.NewPipeline(audio.DefaultConfig())
	if err != nil {
		b.Fatal(err)
	}
	audioFn := pipe.AudioAnalyzer()
	noiseFn := pipe.NoiseAnalyzer()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		raw := w.AudioPCM[i%len(w.AudioPCM)]
		fN := channels.Frame{Domain: channels.Noise, Seq: uint64(i), Data: raw}
		if _, err := noiseFn(ctx, fN); err != nil {
			b.Fatal(err)
		}
		fA := channels.Frame{Domain: channels.Audio, Seq: uint64(i), Data: raw}
		if _, err := audioFn(ctx, fA); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkVideoEnhanceAndAnalyze(b *testing.B) {
	ctx := context.Background()
	w := verify.DefaultWorkload(2)
	norm, err := picture.Normalize(w.Video[0])
	if err != nil {
		b.Fatal(err)
	}
	pipe, err := picture.NewPipeline(picture.DefaultPipelineConfig())
	if err != nil {
		b.Fatal(err)
	}
	vidFn := pipe.VideoAnalyzer()
	motFn := pipe.MotionAnalyzer()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		pts := time.Duration(i) * 40 * time.Millisecond
		fM := channels.Frame{Domain: channels.Motion, Seq: uint64(i), PTS: pts, Data: norm.Analyzer}
		if _, err := motFn(ctx, fM); err != nil {
			b.Fatal(err)
		}
		fV := channels.Frame{Domain: channels.Video, Seq: uint64(i), PTS: pts, Data: norm.Analyzer}
		if _, err := vidFn(ctx, fV); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTextChannelsRoundTrip(b *testing.B) {
	ctx := context.Background()
	w := verify.DefaultWorkload(2)
	c := text.NewByteCodec()
	dlg, err := text.NewDialogueAdapter(c)
	if err != nil {
		b.Fatal(err)
	}
	rt, err := text.NewRoutingAdapter(c)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		msg := w.Dialogue[i%len(w.Dialogue)]
		ids, err := dlg.Analyze(ctx, channels.Frame{Domain: channels.Dialogue, Seq: uint64(i), Data: []byte(msg)})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := dlg.Decode(ids); err != nil {
			b.Fatal(err)
		}

		rawRt := w.Routing[i%len(w.Routing)]
		rIDs, err := rt.Analyze(ctx, channels.Frame{Domain: channels.Routing, Seq: uint64(i), Data: rawRt})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := rt.Decode(rIDs); err != nil {
			b.Fatal(err)
		}
	}
}
