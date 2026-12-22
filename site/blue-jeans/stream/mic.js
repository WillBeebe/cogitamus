import { delayFrames } from './core.js';

export function mountMic(root, pausePlayer = () => {}) {
  const notice = document.createElement('p');
  notice.textContent = 'Use wired headphones and start at low volume. Speakers can cause feedback. The mic stays on this device. Nothing is recorded or uploaded.';
  const controls = document.createElement('div');
  controls.className = 'mic-controls';
  const start = document.createElement('button');
  const swap = document.createElement('button');
  start.type = swap.type = 'button';
  const status = document.createElement('output');
  controls.append(start, swap);
  root.replaceChildren(notice, controls, status);

  let session = null;
  function stop(message = 'Microphone off') {
    const old = session;
    session = null;
    old?.source?.disconnect();
    old?.processor?.disconnect();
    old?.level?.disconnect();
    old?.stream?.getTracks().forEach(track => track.stop());
    old?.ctx?.close().catch(() => {});
    start.textContent = 'Start mic';
    swap.disabled = true;
    swap.textContent = 'Hear raw mic';
    status.textContent = message;
  }
  stop();

  function report(s) {
    const ctx = s.ctx;
    const ms = t => (1000 * t).toFixed(1);
    const out = Number.isFinite(ctx.outputLatency) && ctx.outputLatency > 0
      ? ' · Browser output estimate ' + ms(ctx.outputLatency) + ' ms' : '';
    status.textContent = (s.raw ? 'Raw mic' : 'Cogitamus') + ' · ' +
      (ctx.sampleRate / 1000) + ' kHz · ' + ms(delayFrames / ctx.sampleRate) +
      ' ms processing delay in both modes' + out + '. Total mic-to-ear delay is unmeasured.';
  }

  start.onclick = async () => {
    if (session) return stop();
    if (!navigator.mediaDevices?.getUserMedia || !window.AudioContext || !window.AudioWorkletNode)
      return stop('Microphone monitoring needs HTTPS and a browser with AudioWorklet support.');
    const s = session = { raw: false };
    start.textContent = 'Stop mic';
    status.textContent = 'Waiting for microphone access…';
    try {
      pausePlayer();
      const ctx = s.ctx = new AudioContext({ latencyHint: 'interactive' });
      await Promise.all([
        ctx.resume(),
        ctx.audioWorklet.addModule(new URL('./worklet.js', import.meta.url)),
        navigator.mediaDevices.getUserMedia({
          audio: { channelCount: 1, echoCancellation: false, autoGainControl: false, noiseSuppression: false }
        }).then(stream => {
          if (session !== s) return stream.getTracks().forEach(track => track.stop());
          s.stream = stream;
          stream.getTracks().forEach(track => {
            track.onended = () => { if (session === s) stop('Microphone disconnected'); };
          });
        })
      ]);
      if (session !== s) return;
      s.source = ctx.createMediaStreamSource(s.stream);
      s.processor = new AudioWorkletNode(ctx, 'live-monitor', {
        numberOfInputs: 1, numberOfOutputs: 1, outputChannelCount: [1],
        channelCount: 1, channelCountMode: 'explicit'
      });
      s.processor.onprocessorerror = () => {
        if (session === s) stop('Audio processor stopped. Please restart the mic.');
      };
      s.level = ctx.createGain();
      s.level.gain.setValueAtTime(0, ctx.currentTime);
      s.level.gain.linearRampToValueAtTime(.08, ctx.currentTime + .1);
      s.source.connect(s.processor).connect(s.level).connect(ctx.destination);
      swap.disabled = false;
      report(s);
    } catch (error) {
      if (session === s) stop(error.name === 'NotAllowedError'
        ? 'Microphone access denied. You can still play the demo.'
        : 'Could not start the mic. Check your input device and browser audio settings.');
    }
  };
  swap.onclick = () => {
    const s = session;
    if (!s?.processor) return;
    s.raw = !s.raw;
    s.processor.port.postMessage(s.raw ? 'raw' : 'wet');
    swap.textContent = s.raw ? 'Hear Cogitamus' : 'Hear raw mic';
    report(s);
  };
  window.addEventListener('pagehide', () => stop());
  document.addEventListener('visibilitychange', () => { if (document.hidden && session) stop(); });
  return () => stop();
}
