"""Pipe 720p through a causal detail pass into a 2160p x264 encoder."""
import argparse
import json
import math
import os
from pathlib import Path
import subprocess as sp
import threading
from time import perf_counter as clock, sleep

import numpy as np

p = argparse.ArgumentParser(description=__doc__)
p.add_argument("source")
p.add_argument("--frames", type=int, default=240)
p.add_argument("--start", default="68")
p.add_argument("--paced", action="store_true")
p.add_argument("--filter", default="bilinear", choices=("bilinear", "bicubic", "spline36"))
args = p.parse_args()

# Single-source, successive-turn port of Cogitamus Base at 2dc636df.
tokens = json.loads((Path(__file__).resolve().parents[3]/"lab/base/lesson.json").read_text())["packet"]["tokens"]
assert tokens[:3] == [529, 1, 4]
contrast, persistence = [((a-1)*1001+b-1)/1e6 for a, b in (tokens[3:5], tokens[5:7])]
decay = persistence ** .25


class Mind:
    def __init__(self):
        self.mean = 0

    def step(self, hit):
        p = self.mean * decay
        y = contrast if hit else -contrast
        self.mean = (p+y)/(1+p*y)
        return math.floor(.5+1e6*(1+contrast*self.mean*decay)/2)/1e6


class Detail:
    def __init__(self):
        self.stable, self.detail = Mind(), Mind()
        self.last = None
        self.gain = .2
        self.tmp = np.empty((718,1278), dtype=np.int16)

    def apply(self, raw, i):
        y = np.frombuffer(raw, dtype='u1', count=720*1280).reshape(720,1280)
        if i % 10 == 0:
            q = y[::4,::4].astype('i2')
            m = 0 if self.last is None else np.abs(q-self.last).mean()
            e = np.abs(np.diff(q, axis=1)).mean()
            self.last = q
            if m > 23:
                self.stable, self.detail = Mind(), Mind()
            s, d = self.stable.step(m < 10), self.detail.step(e > 3.1)
            self.gain = .64*self.gain+.36*(.065+.28*s*(1-.65*d))
        # Integer, bounded four-neighbor unsharp pass. Keep chroma unchanged.
        center = y[1:-1,1:-1]
        tmp = self.tmp
        np.multiply(center, 4, out=tmp, dtype='i2')
        tmp -= y[:-2,1:-1]
        tmp -= y[2:,1:-1]
        tmp -= y[1:-1,:-2]
        tmp -= y[1:-1,2:]
        np.clip(tmp, -128, 128, out=tmp)
        tmp *= round(self.gain*256)
        tmp += 512
        tmp >>= 10
        np.clip(tmp, -5, 5, out=tmp)
        tmp += center
        np.clip(tmp, 0, 255, out=tmp)
        center[:] = tmp


fps = 30000/1001
frame_size = 1280*720*3//2
source = args.source
fmt = sp.check_output(['ffprobe', '-v','error','-select_streams','v:0','-show_entries','stream=width,height,r_frame_rate,pix_fmt','-of','json',source])
info = json.loads(fmt)['streams'][0]
assert (info['width'], info['height'], info['r_frame_rate'], info['pix_fmt']) == (1280,720,'30000/1001','yuv420p'), info
ff = ['ffmpeg','-nostdin','-hide_banner','-loglevel','error']
decoder = ff + ['-threads','2','-ss',args.start,'-i',source,'-map','0:v:0','-frames:v',str(args.frames),
                '-threads','1','-pix_fmt','yuv420p','-f','rawvideo','pipe:1']
encoder = ff + ['-f','rawvideo','-video_size','1280x720','-pixel_format','yuv420p','-framerate','30000/1001',
                '-fpsprobesize','0','-probesize','32','-analyzeduration','1','-i','pipe:0',
                '-filter_threads','2','-vf',f'zscale=w=3840:h=2160:f={args.filter}',
                '-c:v','libx264','-threads','6','-preset','ultrafast','-tune','zerolatency',
                '-bf','0','-x264-params','rc-lookahead=0:sync-lookahead=0:sliced-threads=1',
                '-g','60','-crf','23','-flush_packets','1','-f','framecrc','pipe:1']
t0 = clock()
src = sp.Popen(decoder, stdout=sp.PIPE)
dest = sp.Popen(encoder, stdin=sp.PIPE, stdout=sp.PIPE)
starts, finishes, sizes, gains, details = [], [], [], [], []
ready = threading.Event()


def receive():
    for line in dest.stdout:
        if line.startswith(b'#'):
            if line.startswith(b'#dimensions'):
                assert b'3840x2160' in line
            continue
        columns = line.split(b',')
        assert int(columns[1]) == int(columns[2]) == len(finishes)
        sizes.append(int(columns[4]))
        finishes.append(clock())
        ready.set()


reader = threading.Thread(target=receive, daemon=True)
reader.start()
detail = Detail()
raw = bytearray(frame_size)
try:
    for i in range(args.frames):
        if src.stdout.readinto(raw) != len(raw):
            raise RuntimeError("Input ended early")
        if i > 0 and args.paced:
            sleep(max(0, starts[0]+i/fps-clock()))
        starts.append(clock())
        detail.apply(raw, i)
        gains.append(detail.gain)
        details.append((clock()-starts[-1])*1000)
        dest.stdin.write(raw)
        dest.stdin.flush()
        # Never submit a future frame until its predecessor was encoded.
        if not ready.wait(5):
            raise RuntimeError("Encoder stalled awaiting a future frame")
        ready.clear()
    dest.stdin.close()
    reader.join(timeout=5)
    assert src.wait(timeout=5) == dest.wait(timeout=5) == 0
    assert len(finishes) == args.frames
finally:
    for proc in (src, dest):
        if proc.poll() is None:
            proc.kill()
            proc.wait()

warm = 10
cost_ms = 1e3*(np.array(finishes)-np.array(starts))
times = cost_ms[warm:]
print(json.dumps({
    'ffmpeg': sp.check_output(['ffmpeg','-version']).decode().split()[2],
    'source': Path(source).name, 'start_s': float(args.start), 'frames':len(finishes),
    'mode': 'paced' if args.paced else 'saturation', 'scale': args.filter,
    'steady_frames':len(times), 'budget_ms':round(1e3/fps,3),
    'source_to_first_crc_ms':round(1e3*(finishes[0]-t0),3),
    'steady_fps_including_read':round(len(times)/(finishes[-1]-finishes[warm-1]),3),
    'detail_ms_p50':round(float(np.median(details[warm:])),3),
    'raw_to_packet_ms_p50_p95_p99_max':np.percentile(times,[50,95,99,100]).round(3).tolist(),
    'raw_to_packet_over_budget':int(np.sum(times>1000/fps)),
    'deadline_misses':int(np.sum(np.array(finishes[warm:]) > starts[0]+np.arange(warm+1, len(starts)+1)/fps)) if args.paced else None,
    'coded_mbps':round(8*sum(sizes)*fps/len(sizes)/1e6,3),
    'gain_min_max':np.round([min(gains),max(gains)],4).tolist()
}, indent=2))
