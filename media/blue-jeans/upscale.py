"""Cogitamus Base controls luma detail. Feed the original 720p video with restored AAC."""
import math, sys, subprocess as sp, csv, json
from pathlib import Path
import numpy as np
here=Path(__file__).resolve().parent
src,out=map(Path, sys.argv[1:3])
tokens=json.loads((here.parent.parent/'lab/base/lesson.json').read_text())['packet']['tokens']
assert tokens[:3]==[529,1,4]
contrast,persist=[((a-1)*1001+b-1)/1e6 for a,b in (tokens[3:5],tokens[5:7])]
# Port of base/model.go at 2dc636df71291330fb5d31d579392d403e87ecc1
class Mind:
    def __init__(self): self.mean=0
    def step(self,hit):
        p=self.mean*persist**.25
        v=contrast if hit else -contrast
        self.mean=(p+v)/(1+p*v)
        return math.floor(.5+1e6*(1+contrast*self.mean*persist**.25)/2)/1e6
dec=['ffmpeg','-nostdin','-v','error','-threads','3','-i',str(src),'-filter_threads','2','-vf','fps=3,scale=320:180:flags=area,format=gray','-f','rawvideo','-']
raw=sp.check_output(dec)
frames=np.frombuffer(raw,'u1').reshape(-1,180,320)
details,stable=Mind(),Mind()
pv=frames[0].astype('i2')
gain=.2
target=here/'detail.cmd'
with (here/'detail.csv').open('w') as log, target.open('w') as cmd:
    w=csv.writer(log)
    w.writerow(['sec','motion','edge','p_stable','p_detail','cas'])
    for i,pic in enumerate(frames):
        q=pic.astype('i2')
        m=np.abs(q-pv).mean()
        e=np.abs(np.diff(q,axis=1)).mean()
        pv=q
        if m>23: details,stable=Mind(),Mind()
        s=stable.step(m<10)
        d=details.step(e>3.1)
        # Small, damped adjustments. Avoid reinforcing coarse edges in motion.
        gain=.64*gain+.36*(.065+.28*s*(1-.65*d))
        w.writerow([round(i/3,6),round(m,3),round(e,3),s,d,round(gain,4)])
        cmd.write(f'{i/3:.6f} cas strength {gain:.4f};\n')
vf=f'sendcmd=f={target},cas=strength=0.2:planes=1,zscale=w=3840:h=2160:f=spline36'
sp.run(['ffmpeg','-y','-nostdin','-hide_banner','-benchmark','-threads','2','-i',str(src),'-filter_threads','3','-vf',vf,'-c:v','libx264','-threads','6','-preset','veryfast','-crf','20','-g','60','-pix_fmt','yuv420p','-colorspace','bt709','-color_primaries','bt709','-color_trc','bt709','-color_range','tv','-c:a','copy','-movflags','+faststart','-metadata','title=Blue Jeans | Live at ALT 98.7 FM | Cogitamus 4K upscale',str(out)],check=True)
