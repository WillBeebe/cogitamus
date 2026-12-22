import { Inline } from './core.js';

class LiveMonitor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.pipe = new Inline(sampleRate);
    this.port.onmessage = e => { this.pipe.bypass = e.data === 'raw'; };
  }
  process(inputs, outputs) {
    this.pipe.process(inputs[0][0], outputs[0][0]);
    return true;
  }
}

registerProcessor('live-monitor', LiveMonitor);
