// No hardware. Test worklet rendering and UI lifecycle with in-memory Web Audio stubs.
import assert from 'node:assert/strict';
import { mountMic } from '../../site/blue-jeans/stream/mic.js';
globalThis.AudioWorkletProcessor = class { port = {}; };
globalThis.sampleRate = 48000;
let Monitor;
globalThis.registerProcessor = (name, cls) => { assert.equal(name,'live-monitor'); Monitor = cls; };
await import('../../site/blue-jeans/stream/worklet.js');
const m = new Monitor();
const input = new Float32Array(128);
const output = new Float32Array(128);
input[121] = .5;
assert.equal(m.process([[input]], [[output]]), true);
assert(output.every(v => !v));
assert(m.process([[]], [[output]]));
assert.equal(output.findIndex(v => !!v), 89);
assert.equal(output[89], .5);
for (let k = 0; k < 10; k++) m.process([[input]], [[output]]);
m.port.onmessage({data:'raw'});
for (let k = 0; k < 3; k++) m.process([[input]], [[output]]);
assert.equal(m.pipe.wet, 0);

class Element {
  children = [];
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
}
const callbacks = {};
globalThis.window = globalThis;
globalThis.document = {createElement: () => new Element(), addEventListener: (name, cb) => { callbacks[name] = cb; }};
globalThis.addEventListener = document.addEventListener;
let contexts = 0;
class Node {
  connect(dest) { this.connected = dest; return dest; }
  disconnect() { this.connected = null; }
}
const tracks = [];
function grant() {
  const track = { ended: false, stop() {this.ended = true;} };
  tracks.push(track);
  return { getTracks() { return [track]; } };
}
const mic = navigator.mediaDevices = { getUserMedia: async () => grant() };
globalThis.AudioContext = class {
  constructor() {contexts++;}
  currentTime = 0;
  sampleRate = 48000;
  destination = new Node();
  resume = async () => {};
  audioWorklet = {addModule: async url => {assert.equal(url.href,new URL('../../site/blue-jeans/stream/worklet.js', import.meta.url).href);}};
  createMediaStreamSource() {return new Node();}
  createGain() {return Object.assign(new Node(), { gain:{setValueAtTime() {}, linearRampToValueAtTime(v) {assert(v < .1);} }});}
  close = async () => {contexts--;};
};
let mode;
globalThis.AudioWorkletNode = class extends Node {port = {postMessage: value => {mode=value;}};};
let pauses = 0;
const root = new Element();
const stop = mountMic(root, () => { pauses++; });
const [, controls, status] = root.children;
const [start, swap] = controls.children;
assert.equal(contexts, 0);
assert.equal(tracks.length, 0);
await start.onclick();
assert.equal(contexts, 1);
assert.equal(tracks.length, 1);
assert.equal(pauses, 1);
assert(status.textContent.includes('2.0 ms'));
swap.onclick();
assert.equal(mode,'raw');
swap.onclick();
assert.equal(mode,'wet');
await start.onclick();
assert(tracks[0].ended);
assert.equal(contexts, 0);
await start.onclick();
stop();
assert(tracks[1].ended);
await start.onclick();
document.hidden = true;
callbacks.visibilitychange();
assert(tracks[2].ended);
document.hidden = false;
await start.onclick();
callbacks.pagehide();
assert(tracks[3].ended);
let permit;
mic.getUserMedia = () => new Promise(resolve => { permit = resolve; });
const opening = start.onclick();
await start.onclick();
permit(grant());
await opening;
assert(tracks[4].ended);
mic.getUserMedia = async () => { throw new DOMException('Blocked','NotAllowedError'); };
await start.onclick();
assert(status.textContent.includes('denied'));
assert.equal(contexts, 0);
console.log('PASS: worklet registration, impulse across quantum, dry mode, start/stop, visibility, pagehide, late grant and denial.');
