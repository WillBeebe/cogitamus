// Single-source port of Cogitamus Base (base/model.go, 2dc636df).
// lab/base/lesson.json gives contrast .694810 and persistence .980004.
// One bit per consecutive turn. Calling forecast after observe predicts
// the following turn. The general persistence=1 case isn't needed here.
const contrast = .694810;
const decay = Math.sqrt(Math.sqrt(.980004));
export class Mind {
  mean = 0;
  forecast() {
    return Math.round((1 + contrast * (this.mean * decay)) * .5e6) / 1e6;
  }
  observe(hit) {
    const prior = this.mean * decay;
    const y = hit ? contrast : -contrast;
    this.mean = (prior + y) / (1 + prior * y);
  }
}

export const delayFrames = 96;
const mask = 255;
const rail = .985;

// All storage is allocated before rendering. AudioWorklet supplies mono input.
// The output can exceed 1 on repaired peaks. Reserve monitor headroom downstream.
export class Inline {
  noise = new Mind();
  clips = new Mind();
  ring = new Float32Array(mask + 1);
  pos = 0;
  sum = 0;
  diff = 0;
  count = 0;
  last = 0;
  gain = 1;
  target = 1;
  repaired = 0;
  wet = 1;
  bypass = false;

  constructor(rate) {
    this.slice = Math.min(48, Math.max(1, Math.round(rate / 1000)));
    this.attack = 1 - Math.exp(-1 / (.00025 * rate));
    this.release = 1 - Math.exp(-1 / (.060 * rate));
    this.mixStep = 1 / (.005 * rate);
  }

  // Quiet broadband energy can be attenuated between events. Leave loud
  // signals and low-frequency tones alone. A rising signal opens the gate
  // before it exits the delay. No long spectral window or reference bank.
  envelope(x) {
    this.sum += x * x;
    const dx = x - this.last;
    this.diff += dx * dx;
    this.last = x;
    if (++this.count < this.slice) return;
    const hiss = this.sum > 1e-12 && this.sum < this.slice * 9e-5 &&
                 this.diff > .4 * this.sum;
    this.noise.observe(hiss);
    this.target = hiss ? 1 - .75 * this.noise.forecast() : 1;
    this.count = this.diff = this.sum = 0;
  }

  // Only attempt short near-full-scale plateaus. A bounded cubic joins
  // the unclipped neighbors with their local slopes. Overlong runs pass
  // unchanged. Repeated rail contacts increase correction confidence.
  repair(i) {
    const a = this.ring;
    const s = Math.sign(a[i]);
    let n = 1;
    while (n <= 80 && s * a[(i + n) & mask] >= rail) n++;
    if (n < 2 || n > 80) return false;
    const left = s * a[(i - 1) & mask];
    const right = s * a[(i + n) & mask];
    const rise = left - s * a[(i - 2) & mask];
    const fall = right - s * a[(i + n + 1) & mask];
    if (left < .55 || right < .55 || rise <= 0 || fall <= 0) return false;
    const amount = .5 + .5 * this.clips.forecast();
    for (let j = 0; j < n; j++) {
      const t = (j + 1) / (n + 1);
      const u = 1 - t;
      const h = left * u * u * (1 + 2*t) + right * t * t * (1 + 2*u) +
                (n + 1) * t * u * (rise * u + fall * t);
      const p = (i + j) & mask;
      const delta = Math.max(0, Math.min(1.45, h) - s * a[p]);
      if (delta > 0) {
        a[p] += s * amount * delta;
        this.repaired++;
      }
    }
    return true;
  }

  // Keep an unmodified delay in parallel for a click-free, time-aligned A/B.
  dry = new Float32Array(mask + 1);

  process(input, output) {
    let event = false;
    for (let k = 0; k < output.length; k++) {
      const x = input ? input[k] : 0;
      const i = this.pos;
      this.dry[(i + delayFrames) & mask] = this.ring[(i + delayFrames) & mask] = x;
      this.envelope(x);
      if (Math.abs(this.ring[i]) >= rail && Math.abs(this.ring[(i - 1) & mask]) < rail)
        event = this.repair(i) || event;
      this.gain += (this.target - this.gain) * (this.target > this.gain ? this.attack : this.release);
      this.wet = this.bypass ? Math.max(0, this.wet - this.mixStep) : Math.min(1, this.wet + this.mixStep);
      output[k] = this.dry[i] + this.wet * (this.gain * this.ring[i] - this.dry[i]);
      this.pos = (i + 1) & mask;
    }
    this.clips.observe(event);
  }
}
