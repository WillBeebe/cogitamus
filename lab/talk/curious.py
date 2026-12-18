"""Choose questions in the native peer and relay only signed role requests."""
import argparse
import base64
from contextlib import contextmanager
from http.server import HTTPServer
import io
import json
from pathlib import Path
import wave

from collective import Peer, connect, learn
from device import Circuit, decode, encode, sha
from event_dialogue import encode_event
from server import Handler

ROOT = Path(__file__).parent
# Public hypotheses, identical across the two witnesses. Neither the question
# index nor an answer is embedded in the native selector's public options.
OPTIONS = [
    dict(actor='ben', item='book', role='brother', names='finn jack eli sam max ian'.split()),
    dict(actor='leo', item='compass', role='cousin', names='nora ruth lara vera'.split()),
    dict(actor='kate', item='map', role='teammate', names='rose paul zoe john mae tom ann will'.split()),
    dict(actor='alex', item='camera', role='colleague', names='jane dean mia kim luke lily'.split()),
]
# Private classroom examples for the two fixed demonstrations. Do not use
# these fixtures to estimate performance. The benchmark draws fresh worlds.
KNOWN = {'cedar': {0:'sam', 1:'nora'}, 'birch': {2:'tom', 3:'jane'}}


def model():
    return json.loads((ROOT/'curiosity-results.json').read_text())['model']


def setup():
    rates = {p: {role: (n['hits']+1)/(n['asks']+2) for role,n in roles.items()}
             for p,roles in model()['counts'].items()}
    return dict(devices=['Mac','Elora'], options=OPTIONS, rates=rates)


@contextmanager
def peers():
    with Peer('Mac','--curiosity-peer') as mac, Peer('Elora','--curiosity-peer') as elora:
        yield mac, elora, connect(mac, elora)


def tell(witness, index, person, status=2):
    o = OPTIONS[index]
    tokens = encode_event(('relation',status,o['actor'],'',person,o['role'],''))
    result = witness.command('local', tokens=tokens)
    assert result['answer']['state'] == 'recorded'


def open_round(elora, profile, budget, policy, train=False, options=OPTIONS):
    return elora.command('round', round=dict(profile=profile,budget=budget,options=options,
                                             model=policy,train=train))['status']


def join_voice(*clips):
    target = io.BytesIO()
    with wave.open(target,'wb') as track:
        track.setparams((1,2,24000,0,'NONE','not compressed'))
        for clip in clips:
            with wave.open(io.BytesIO(clip)) as source:
                assert source.getparams()[:3] == (1,2,24000)
                raw = source.readframes(source.getnframes())
                assert any(raw)
                track.writeframes(raw)
                track.writeframes(bytes(2*7200))
    return target.getvalue()


def exercise(mac, elora, circuit, profile, policy, budget, audio=False):
    for i,name in KNOWN[profile].items():
        tell(mac,i,name)
    frozen = model() if policy=='learned' else {'counts':None}
    status = open_round(elora,profile,budget,frozen)
    steps, transfers = [], []
    while status['next'] >= 0:
        i = status['next']
        o = OPTIONS[i]
        question = f"Who is {o['actor'].title()}’s {o['role']}?"
        if audio:
            spoken = decode(elora.command('speak', text=question)['wav'])
        transfer = learn(elora,mac)
        transfers.append(transfer)
        status = elora.command('status')['status']
        step = status['steps'][-1].copy()
        person = step['person']
        assert step['index']==i and status['spent']==len(steps)+1
        assert person==KNOWN[profile].get(i,'') and frozen == status['model']
        reply = (f"That’s {person.title()}." if person else "I don’t know.")
        summary = (f"Then {o['actor'].title()} plans to give the {o['item']} to {person.title()}."
                   if person else f"I still don’t know who will get the {o['item']}.")
        step.update(question=question,reply=reply,summary=summary,root=transfer['matching_root'])
        if audio:
            clip = join_voice(spoken,decode(mac.command('speak', text=reply)['wav']),
                              decode(elora.command('speak', text=summary)['wav']))
            step.update(voice=encode(clip), voice_sha256=sha(clip))
        steps.append(step)
    assert len(steps)==budget and len({s['index'] for s in steps})==budget
    denied = elora.command('request',expect_error=True)
    assert 'packet' not in denied and elora.command('status')['status']==status
    result = dict(profile=profile,policy=policy,budget=budget,initial_bits=status['initial_bits'],
                  remaining_bits=status['remaining_bits'],steps=steps)
    trace = dict(result, options=OPTIONS, model=frozen, circuit=circuit, transfers=transfers,
                 extra_question_rejected=True, steps=[{k:v for k,v in s.items() if k!='voice'} for s in steps])
    return result, trace


def two_devices(args, profile, policy, budget, output=None):
    args.curiosity = True
    with Circuit(args) as pair:
        result,trace = exercise(pair.a,pair.b,dict(call=pair.call,pins=pair.pins),
                                profile,policy,budget,True)
        trace['devices'] = [pair.a.info,pair.b.info]
    if output:
        output.mkdir(parents=True,exist_ok=False)
        data = join_voice(*(base64.b64decode(s['voice']) for s in result['steps']))
        trace['audio_sha256'] = sha(data)
        (output/'conversation.wav').write_bytes(data)
        (output/'trace.json').write_text(json.dumps(trace,indent=2)+'\n')
    return result


def display(result):
    print(result['profile'], result['policy'], flush=True)
    for step in result['steps']:
        print('Elora',step['question'],'Mac',step['reply'],'Elora',step['summary'],flush=True)
    print('Bits resolved', round(result['initial_bits']-result['remaining_bits'],3), flush=True)


class Console(Handler):
    def do_GET(self):
        if not self.allowed():
            return self.respond({},403)
        if self.path=='/':
            return self.respond((ROOT/'curiosity.html').read_bytes())
        if self.path=='/setup':
            return self.respond(setup())
        return self.respond({},404)

    def do_POST(self):
        if not self.allowed() or self.headers.get('Origin')!='http://'+self.headers.get('Host',''):
            return self.respond({},403)
        if self.path!='/round':
            return self.respond({},404)
        try:
            length=int(self.headers.get('Content-Length','0'))
            if not 0<length<=512 or self.headers.get_content_type()!='application/json':
                raise ValueError('Expected round settings.')
            data=json.loads(self.rfile.read(length))
            if not isinstance(data,dict) or set(data)!={'profile','policy','budget'} or (
                    data['profile'] not in ('cedar','birch') or data['policy'] not in ('cold','learned')
                    or type(data['budget']) is not int or data['budget'] not in (1,2)):
                raise ValueError('Choose a witness, a policy and one or two questions.')
            return self.respond(two_devices(self.server.args,**data))
        except (ValueError,TypeError,KeyError) as error:
            return self.respond({'error':str(error)[:200]},400)
        except (OSError,RuntimeError,AssertionError):
            return self.respond({'error':'The two minds could not complete a verified exchange.'},503)


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    commands=parser.add_subparsers(dest='mode',required=True)
    commands.add_parser('check')
    for name in ('text','demo','serve'):
        cmd=commands.add_parser(name)
        if name!='text':
            cmd.add_argument('--target',required=True)
            cmd.add_argument('--host-key-alias')
            cmd.add_argument('--remote-root',required=True)
        if name=='demo':
            cmd.add_argument('--output',type=Path,required=True)
        if name=='serve':
            cmd.add_argument('--port',type=int,default=8181)
        else:
            cmd.add_argument('--budget',choices=(1,2),type=int,default=2)
            cmd.add_argument('--profile',choices=tuple(KNOWN),default='cedar')
            cmd.add_argument('--policy',choices=('learned','cold'),default='learned')
    args=parser.parse_args()
    if args.mode=='text':
        with peers() as pair:
            display(exercise(*pair,args.profile,args.policy,args.budget)[0])
    elif args.mode=='demo':
        display(two_devices(args,args.profile,args.policy,args.budget,args.output))
    elif args.mode=='check':
        from curiosity_checks import check
        check()
    else:
        with HTTPServer(('127.0.0.1',args.port),Console) as server:
            server.args=args
            print(f'Curiosity lab on http://127.0.0.1:{server.server_port}/',flush=True)
            server.serve_forever()


if __name__=='__main__':
    main()
