// Node 22+ and FFmpeg. Run with node media/blue-jeans/bench.mjs <before-after.wav>.
import { execFileSync } from 'node:child_process';
import assert from 'node:assert/strict';
import { performance } from 'node:perf_hooks';
import os from 'node:os';
import { delayFrames, Inline, Mind } from '../../site/blue-jeans/stream/core.js';

const rate = 48000;
const block = 128;
const starts = [0, 11.15, 22.3, 33.45];
const source = process.argv[2] ?? 'media/Blue-Jeans-Before-After.wav';
const extract = start => {
  const bytes = execFileSync('ffmpeg', ['-nostdin', '-loglevel', 'error', '-threads', '1',
    '-ss',String(start),'-i',source,'-t','5','-ac','1','-ar',String(rate),'-f','f32le','-'],
    { maxBuffer: 2e6 });
  const x = new Float32Array(bytes.buffer, bytes.byteOffset, bytes.byteLength / 4);
  assert.equal(x.length, rate * 5);
  return x;
};
const music = new Float32Array(rate * 20);
starts.forEach((s, i) => music.set(extract(s), i * rate * 5));
function run(x, dry = false, sr = rate, neutral = false) {
  const pipe = new Inline(sr);
  if (neutral) {
    pipe.clips.forecast = pipe.noise.forecast = () => .5;
  }
  pipe.bypass = dry;
  if (dry) pipe.wet = 0;
  const padded = new Float32Array(Math.ceil((x.length + delayFrames) / block) * block);
  const out = new Float32Array(padded.length);
  padded.set(x);
  for (let i = 0; i < padded.length; i += block) {
    pipe.process(padded.subarray(i, i + block), out.subarray(i, i + block));
  }
  assert(out.every(Number.isFinite));
  return { samples: out.subarray(delayFrames, x.length + delayFrames),
           delay: out.findIndex(v => v !== 0) - x.findIndex(v => v !== 0),
           repaired: pipe.repaired };
}
function benchmark(x) {
  const blocks = x.length / block;
  assert(Number.isInteger(blocks));
  const parts = Array.from({length: blocks}, (_,i) => x.subarray(i*block, (i+1)*block));
  const y = new Float32Array(block);
  const pipe = new Inline(rate);
  for (let i = 0; i < 1000; i++) pipe.process(parts[i], y);
  const times = new Float64Array(blocks);
  const begin = performance.now();
  for (let i = 0; i < blocks; i++) {
    const t = performance.now();
    pipe.process(parts[i], y);
    times[i] = (performance.now() - t) * 1000;
  }
  const cpuMs = performance.now() - begin;
  times.sort();
  return { blocks, elapsed_ms: +cpuMs.toFixed(2),
    p50_us: +times[Math.floor(.5 * blocks)].toFixed(2),
    p95_us: +times[Math.floor(.95 * blocks)].toFixed(2),
    p99_us: +times[Math.floor(.99 * blocks)].toFixed(2),
    max_us: +times.at(-1).toFixed(2),
    late_blocks: times.filter(t => t > block * 1e6/rate).length };
}
const deltaPower = (x, y, start = 0, end = x.length) => {
  let sum = 0;
  for (let i = start; i < end; i++) sum += (x[i] - y[i]) ** 2;
  return sum;
};
const db = (a, b) => +(10 * Math.log10(a/b)).toFixed(3);
const errDeltaDb = (clean, x, y) => db(deltaPower(clean, x), deltaPower(clean, y));
const mind = new Mind();
assert.equal(mind.forecast(), .5);
mind.observe(true);
assert.equal(mind.forecast(), Math.round(.5e6 * (1 + .69481**2 * .980004**.25))/1e6);
const impulse = new Float32Array(rate);
impulse[97] = .75;
const impulseTests = [44100,48000,96000].map(r => {
  const hit = run(impulse, false, r);
  assert.equal(hit.delay, delayFrames);
  assert.deepEqual(hit.samples, impulse);
  return [r, hit.delay];
});
assert.deepEqual(run(music, true).samples, music);
const real = run(music);
const hot = music.map(v => 4*v);
const clip = x => x.map(v => Math.min(1, Math.max(-1, v)));
const overloaded = clip(hot);
const corrected = run(overloaded);
const fixed = run(overloaded, false, rate, true);
assert.deepEqual(run(overloaded, true).samples, overloaded);
const tone = Float32Array.from({length: rate*5}, (_, i) =>
  1.2 * Math.sin(2 * Math.PI * 391.995 * i / rate) + .1 * Math.sin(2 * Math.PI * 783.99 * i / rate + .3));
const clipped = clip(tone);
const repairedTone = run(clipped);
const errorDb = errDeltaDb(tone, clipped, repairedTone.samples);
assert(errorDb > 0);
let seed = 17;
const hiss = Float32Array.from({length: rate}, () => {
  seed = (Math.imul(1664525, seed) + 1013904223) >>> 0;
  return .012 * (seed / 4294967296 - .5);
});
const quiet = new Float32Array(rate);
const cleanHiss = run(hiss).samples;
const noisePowerDb = db(deltaPower(quiet, cleanHiss, rate/2), deltaPower(quiet, hiss, rate/2));
assert(noisePowerDb < -1);
const nonstop = new Float32Array(1024).fill(1);
assert.deepEqual(run(nonstop).samples, nonstop);
const plain = Float32Array.from({length: rate}, (_, i) => .3 * Math.sin(2 * Math.PI * 231 * i / rate));
assert.deepEqual(run(plain).samples, plain);
console.log(JSON.stringify({
  runtime:process.version, cpu:os.cpus()[0].model, sample_rate:rate,
  algorithm_delay_samples:impulseTests, budget_us:+(block*1e6/rate).toFixed(2),
  excerpts: {seconds: music.length/rate, repaired_samples:real.repaired,
    changed_samples:real.samples.filter((v,i)=>v!==music[i]).length, timing:benchmark(music)},
  amplified_excerpts_4x_clipped_at_1: {
    clipped_samples:hot.filter(v=>Math.abs(v)>1).length, repaired_samples:corrected.repaired,
    error_reduction_dB:errDeltaDb(hot, overloaded, corrected.samples),
    fixed_50_50_error_reduction_dB:errDeltaDb(hot, overloaded, fixed.samples),
    timing:benchmark(overloaded) },
  clipped_two_tone: { repaired_samples:repairedTone.repaired, error_reduction_dB:errorDb },
  noise_only_final_half_second_dB:noisePowerDb,
  fixed_50_50_noise_only_final_half_second_dB:db(deltaPower(quiet, run(hiss,false,rate,true).samples,rate/2),deltaPower(quiet,hiss,rate/2)),
  clean_tone_and_delayed_bypass_bit_exact:true
}, null, 2));
