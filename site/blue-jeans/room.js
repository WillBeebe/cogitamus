import {mountMic} from './stream/mic.js';
const $ = id => document.getElementById(id);
const video = $('movie'), base = './blue-jeans/media/v1/';
const marks = [21.20,69.90,132.40,180.75,0], fullLength = 9910272/44100;
const moments = [...$('moments').querySelectorAll('button')];
const mixes = [$('original'),$('restored')];
let index=1, selected=0, position=0, playing=false, generation=0;
let context, library, local, active, gains, monitor, source, output, peaks=[], animation=0;
let quality = !!video.canPlayType('video/mp4; codecs="av01.0.12M.08"') &&
  !navigator.connection?.saveData && window.innerWidth>875;
const start = () => marks[index];
const duration = () => index===4 ? fullLength : 5;
const paired = () => index!==4 || !!local;
const pressed = (el,yes) => el.setAttribute('aria-pressed',String(yes));
function label(el,title){el.title=title;el.setAttribute('aria-label',title)}
function clock(t){
  return Math.floor(t/60)+':'+String(Math.floor(t%60)).padStart(2,'0');
}
function audio(){
  if(!context){
    context=new AudioContext({latencyHint:'interactive'});
    source=context.createMediaElementSource(video);
    output=context.createGain();
    source.connect(output).connect(context.destination);
    gains=mixes.map(()=>{const g=context.createGain();g.connect(context.destination);return g});
    monitor=context.createAnalyser();
    monitor.fftSize=1024;
    for(const g of [output,...gains]) g.connect(monitor);
  }
  return context.resume();
}
async function read(name){
  const r=await fetch(base+name);
  if(!r.ok)throw Error('Media unavailable');
  return context.decodeAudioData(await r.arrayBuffer());
}
function pairs(){
  if(!library)library=Promise.all(['original.flac','restored.flac'].map(read)).catch(e=>{library=null;throw e});
  return library;
}
function setMix(i,ramp=true){
  if(i===0 && !paired())return;
  selected=i;
  mixes.forEach((el,j)=>pressed(el,i===j));
  $('badge').dataset.b=String(i===1);
  $('badge').textContent=i?'B · Cogitamus':'A · Original';
  if(!gains)return;
  const t=context.currentTime;
  gains.forEach((g,j)=>{
    const p=g.gain, v=p.value, goal=i===j?1:0;
    p.cancelScheduledValues(t);
    if(ramp && active){
      p.setValueAtTime(v,t);
      p.linearRampToValueAtTime(goal,t+.018);
    }else p.setValueAtTime(goal,t);
  });
}
function update(){
  $('original').disabled=!paired();
  $('hint').textContent=index!==4?'Switch while it plays. Each five-second loop is matched for loudness.':
    local?'Switch at any point. The original plays from your device.':'Restored stereo throughout. Open the original file below to switch across the whole song.';
  moments.forEach((m,i)=>pressed(m,index===i));
  setMix(paired()?selected:1,false);
  $('seek').max=duration();
  $('end').textContent=clock(index===4?Math.round(fullLength):start()+duration());
  $('center').hidden=playing;
  $('badge').hidden=!playing;
  label($('play'),playing?'Pause':'Play');
  $('playicon').setAttribute('d',playing?'M5 4h5v16H5zM14 4h5v16h-5z':'M6 3v18l15-9z');
  draw();
}
function canvas(id){
  const c=$(id), w=c.clientWidth, h=c.clientHeight, d=Math.min(2,window.devicePixelRatio||1);
  if(c.width!==Math.round(w*d)||c.height!==Math.round(h*d)){
    c.width=Math.round(w*d);c.height=Math.round(h*d);
  }
  const ctx=c.getContext('2d');
  ctx.setTransform(d,0,0,d,0,0);
  ctx.clearRect(0,0,w,h);
  return [ctx,w,h];
}
const data=new Float32Array(1024);
function draw(){
  const f=position/duration(), time=clock(start()+position);
  $('time').textContent=time;
  $('seek').value=position;
  $('seek').setAttribute('aria-valuetext',time);
  const [c,w,h]=canvas('wave');
  for(let x=0;x<w;x+=4){
    const k=(start()+duration()*x/w)/fullLength*(peaks.length-1);
    const a=peaks[Math.floor(k)]||0,b=peaks[Math.ceil(k)]||a;
    const amp=2+(a+(b-a)*(k%1))/255*(h-5);
    c.fillStyle=x<=f*w?'#ffc60a':'#898790';
    c.fillRect(x,(h-amp)/2,2,amp);
  }
  c.fillStyle='#fff';c.fillRect(f*(w-2),0,2,h);
  if(!$('scope').hidden){
    const [p,width,height]=canvas('scope');
    p.fillStyle='#14141c';p.fillRect(0,0,width,height);
    if(monitor)monitor.getFloatTimeDomainData(data);
    p.lineWidth=2;p.strokeStyle=selected?'#9caeff':'#ff6649';p.beginPath();
    data.forEach((a,i)=>p.lineTo(width*i/(data.length-1),height*(.5-.56*a)));
    p.stroke();
  }
}
function here(){
  if(active){
    const elapsed=active.offset+Math.max(0,context.currentTime-active.begin);
    return index===4?Math.min(fullLength,elapsed):elapsed%5;
  }
  return playing && !paired()?video.currentTime:position;
}
function stopNodes(){
  if(active)for(const src of active.nodes){src.stop();src.disconnect()}
  active=null;
}
function pause(){
  position=here();
  generation++;playing=false;
  cancelAnimationFrame(animation);
  video.pause();video.playbackRate=1;
  stopNodes();update();$('status').textContent='';
}
function tick(){
  if(!playing)return;
  position=here();
  if(index===4 && (position>=duration() || (video.ended&&!active))){
    pause();position=0;update();return;
  }
  if(active && !video.seeking && video.readyState>=2){
    const diff=start()+position-video.currentTime;
    if(Math.abs(diff)>.095){
      video.currentTime=start()+position;
      video.playbackRate=1;
    }else video.playbackRate=Math.abs(diff)>.032?1+diff*.5:1;
    if(video.paused && !video.ended)video.play().catch(()=>{});
  }
  draw();
  animation=requestAnimationFrame(tick);
}
async function play(){
  if(playing)return;
  stopMic();
  if(position>=duration()-.005)position=0;
  const id=++generation;
  playing=true;update();$('status').textContent='Loading…';
  try{
    const ready=audio();
    setMix(selected,false);
    output.gain.value=paired()?0:1;
    const tracks=paired()?(index===4?local:pairs()):null;
    video.currentTime=start()+position;
    await Promise.all([ready,video.play(),tracks]);
    if(id!==generation)return;
    if(tracks){
      const bank=await tracks;
      if(id!==generation)return;
      const offset=position, begin=context.currentTime+.015;
      const nodes=bank.map((buf,i)=>{
        const node=context.createBufferSource();
        node.buffer=buf;
        node.connect(gains[i]);
        const from=index===4?0:index*5;
        if(index!==4){node.loop=true;node.loopStart=from;node.loopEnd=from+5}
        node.start(begin,from+offset);
        return node;
      });
      active={nodes,begin,offset};
      if(Math.abs(video.currentTime-start()-offset)>.07)video.currentTime=start()+offset;
    }
    $('status').textContent='';
    tick();
  }catch(e){
    if(id!==generation)return;
    pause();
    if(quality){switchQuality(false);$('status').textContent='Switched to 720p. Press play to retry.'}
    else $('status').textContent='Could not start playback. Retry or use the MP4 download.';
  }
}
function toggle(){if(playing)pause();else play()}
function cue(i,auto=playing){
  pause();index=i;position=0;video.currentTime=start();update();
  if(auto)play();
}
function switchQuality(uhd){
  const resume=playing;pause();quality=uhd;
  pressed($('hd'),!uhd);pressed($('uhd'),uhd);
  video.src=base+(uhd?'Blue-Jeans-4K.mp4':'Blue-Jeans.mp4');
  if(resume)play();
}
video.addEventListener('error',()=>{
  if(quality){switchQuality(false);$('status').textContent='Using the 720p playback copy.'}
  else{pause();$('status').textContent='Video unavailable. Try the download link.'}
});
$('seek').oninput=e=>{
  const next=Number(e.target.value),resume=playing;
  pause();position=next;
  video.currentTime=start()+position;
  if(resume)play();else draw();
};
$('hd').onclick=()=>switchQuality(false);
$('uhd').onclick=()=>switchQuality(true);
$('play').onclick=$('screen').onclick=toggle;
mixes.forEach((m,i)=>m.onclick=()=>setMix(i));
moments.forEach((m,i)=>m.onclick=()=>cue(i,true));
document.querySelector('.jump').onclick=()=>{$('room').scrollIntoView({block:'center'});cue(1,true)};
$('hide').onclick=$('audioOnly').onclick=()=>{
  const off=$('scope').hidden;
  $('scope').hidden=!off;
  $('slash').toggleAttribute('hidden',!off);
  pressed($('audioOnly'),off);
  label($('audioOnly'),$('hide').textContent=off?'Show video':'Hide video');
  draw();
};
$('expand').hidden=!document.fullscreenEnabled;
$('expand').onclick=async()=>{
  try{if(document.fullscreenElement)await document.exitFullscreen();else await $('room').requestFullscreen()}
  catch{$('status').textContent='Fullscreen is unavailable in this browser.'}
};
document.onfullscreenchange=()=>{label($('expand'),document.fullscreenElement?'Exit fullscreen':'Enter fullscreen');draw()};
document.addEventListener('keydown',e=>{
  if(e.ctrlKey||e.altKey||e.metaKey||e.repeat||e.target.closest('input,textarea,select'))return;
  if(e.key.toLowerCase()==='a')setMix(0);
  if(e.key.toLowerCase()==='b')setMix(1);
  if(e.code==='Space' && !e.target.closest('button,summary,a')){e.preventDefault();toggle()}
});
window.addEventListener('resize',draw);
window.addEventListener('pagehide',pause);
const stopMic=mountMic($('mic'),pause);
switchQuality(quality);update();
fetch(base+'peaks.json').then(r=>r.json()).then(p=>{peaks=p;draw()}).catch(()=>{});

// Only accept a local original if the waveform matches all four excerpts.
// Estimate a constant codec delay on the left channel at the AudioContext rate.
function align(buf,ref){
  const sr=buf.sampleRate, a=buf.getChannelData(0), b=ref.getChannelData(0);
  if(Math.abs(buf.duration-fullLength)>.24 || buf.numberOfChannels!==2)throw Error('length');
  const delays=[], levels=[], correlations=[];
  for(let i=0;i<4;i++){
    const t=Math.round((marks[i]+.4)*sr), u=Math.round((5*i+.4)*sr);
    let best=-1,lag=0,gain=0;
    for(let d=-Math.round(.075*sr);d<=Math.round(.075*sr);d++){
      let xx=0,yy=0,xy=0;
      for(let j=0;j<sr*4;j+=197){
        const x=a[t+d+j],y=b[u+j];
        xx+=x*x;yy+=y*y;xy+=x*y;
      }
      const r=xy/Math.sqrt(xx*yy);
      if(r>best){best=r;lag=d;gain=xy/xx}
    }
    if(best<.92)throw Error('data');
    delays.push(lag);levels.push(gain);correlations.push(best);
  }
  if(Math.max(...delays)-Math.min(...delays)>4)throw Error('drift');
  const shift=delays.sort((x,y)=>x-y)[1];
  return {shift,levels,correlations};
}
async function loadLocal(f){
  if(f.size>260e6)throw Error('size');
  const [refs,raw,wet]=await Promise.all([pairs(),f.arrayBuffer().then(b=>context.decodeAudioData(b)),read('Blue-Jeans.mp4')]);
  const a=align(raw,refs[0]),b=align(wet,refs[1]);
  const control=align(raw,refs[1]);
  if(a.correlations.some((r,i)=>r<=control.correlations[i]))throw Error('restored or unrelated');
  const scale=a.levels.map((g,i)=>g/b.levels[i]).sort((x,y)=>x-y);
  const gain=(scale[1]+scale[2])*.5;
  if(!Number.isFinite(gain)||gain<=0||gain>2)throw Error('gain');
  for(const [buf,{shift},level] of [[raw,a,gain],[wet,b,1]]){
    for(let ch=0;ch<2;ch++){
      const x=buf.getChannelData(ch);
      if(shift>0){x.copyWithin(0,shift);x.fill(0,x.length-shift)}
      if(shift<0){x.copyWithin(-shift,0);x.fill(0,0,-shift)}
      if(level!==1)for(let j=0;j<x.length;j++)x[j]*=level;
    }
  }
  return [raw,wet];
}
$('file').onchange=async e=>{
  const f=e.target.files[0];if(!f)return;
  pause();$('file').disabled=true;
  $('match').textContent='Checking all four passages on this device…';
  try{
    await audio();const result=await loadLocal(f);
    pause();local=result;cue(4,false);setMix(0);
    $('match').textContent='Matched all four passages. Play the full performance and switch with A and B.';
    $('room').scrollIntoView({block:'center'});
  }catch(e){
    $('match').textContent='Could not align that file. Try the original 3:45 recording as stereo WAV or M4A.';
  }finally{$('file').disabled=false;$('file').value=''}
};
