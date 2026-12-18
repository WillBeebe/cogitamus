"""Replay one paid question per case, with no switch signal in the learner input."""
import argparse
import hashlib
from http.server import HTTPServer
import json
import math
import subprocess
from pathlib import Path

from collective import learn
from curious import model, peers, join_voice
from device import Circuit, decode, sha
from event_dialogue import encode_event
from language import name_tokens
from server import Handler

ROOT = Path(__file__).parent
PROOF = ROOT/'adaptive-evidence'
PROFILE, SWITCH, LENGTH = 'cedar', 33, 120
ROLES = ['brother', 'cousin', 'teammate', 'colleague']
CHANCES = [90,66,34,10]
ACTORS = 'ben leo grace kate alex emma james ada rose daniel zoe victor'.split()
ITEMS = 'book camera map compass coat painting atlas violin lamp scarf notebook key'.split()
NAMES = 'sam finn maya jo jack ian ava luke tara jane ella ruth nora lina tom will eve eric jill paul kim tessa rory'.split()


def draw(turn, tag):
    return int.from_bytes(hashlib.sha256(f'adaptive/1/{turn}/{tag}'.encode()).digest(), 'big')


def case(turn):
    # Independent cases. Only the simulator computes the schedule and the
    # four potential replies. The next-plans command receives options alone.
    def mix(kind, values):
        return sorted(values, key=lambda x: draw(turn, f'{kind}/{x}'))
    order = mix('role',ROLES)
    names = mix('name',sorted(set(NAMES)))
    options, reports, answers = [], [], []
    for actor,item,role,n in zip(mix('actor',ACTORS),mix('item',ITEMS),order,mix('count',[2,3,6,8])):
        candidates,names = names[:n],names[n:]
        options.append(dict(actor=actor,role=role,item=item,names=candidates))
        chances = CHANCES if turn < SWITCH else CHANCES[::-1]
        name = ''
        if draw(turn,'known/'+role)%100 < chances[ROLES.index(role)]:
            name = candidates[draw(turn,'target/'+role)%n]
            reports.append(encode_event(('relation',2,actor,'',name,role,'')))
        answers.append(name)
    return options,reports,answers


def frozen_gain(options, answers, counts):
    def score(i):
        c = counts[options[i]['role']]
        return (c['hits']+1)/(c['asks']+2)*math.log2(len(options[i]['names']))
    i = max(range(len(options)),key=score)
    return math.log2(len(options[i]['names'])) if answers[i] else 0


def run(mac, elora, circuit, directory=None, selective=False):
    prior = model()
    turns, transfers = [], []
    for n in range(1,LENGTH+1):
        options,reports,answers = case(n)
        mac.command('witness',reports=reports)
        if n == 1:
            config=dict(budget=1,profile=PROFILE,options=options,model=prior)
            if selective:
                del config['model']
                config['history']=json.loads(subprocess.check_output(
                    ['go','run','-mod=readonly','../curiosity/bench','-history'],cwd=ROOT))
            initial=elora.command('adaptive',round=config)['status']
        else:
            initial=elora.command('next-plans',round=dict(options=options))['status']
        assert initial['spent']==0 and initial['adaptive']['turn']==n
        i=initial['next']
        assert 0<=i<len(options)
        o=options[i]
        transaction=learn(elora,mac)
        transfers.append(transaction)
        final=elora.command('status')['status']
        step=final['steps'][0]
        assert final['spent']==1 and final['next']==-1 and len(final['steps'])==1
        assert step['index']==i and step['person']==answers[i]
        assert 'packet' not in elora.command('request',expect_error=True)
        before,after=initial['adaptive'],final['adaptive']
        question=f"Who is {o['actor'].title()}’s {o['role']}?"
        reply=f"That’s {answers[i].title()}." if answers[i] else "I don’t know."
        row=dict(turn=n,actor=o['actor'],item=o['item'],role=o['role'],index=i,
                 rates=before['rates'],after=after['rates'],probe=before['probe'],
                 alarm=after['alarm'],scope=after['scope'],surprise=round(after['surprise'],8),
                 person=answers[i],question=question,reply=reply,bits=round(step['bits'],8),
                 frozen_bits=round(frozen_gain(options,answers,prior['counts'][PROFILE]),8),
                 root=transaction['matching_root'])
        turns.append(row)
        if after['alarm'] or n in (1,SWITCH,LENGTH):
            print(n,question,reply,after['scope'],flush=True)
    report=dict(circuit=circuit,profile=PROFILE,switch_turn=SWITCH,turns=turns,
                transfers=transfers,physical=directory is not None,
                extra_requests_rejected=LENGTH)
    if directory:
        # Sonify selected observed exchanges only after all choices are locked.
        report['devices']=[mac.info,elora.info]
        if selective:
            report['policy']='selective'
        directory.mkdir(parents=True,exist_ok=False)
        save=lambda: (directory/'trace.json').write_text(json.dumps(report,indent=2)+'\n')
        save()
        alarm=next((r['turn'] for r in turns if r['alarm'] and r['turn']>=SWITCH),None)
        clip_turns={1,SWITCH,LENGTH}
        if alarm:
            clip_turns.add(alarm)
            probe=next((r['turn'] for r in turns if r['turn']>alarm and r['probe'] and r['person']),None)
            if probe:
                clip_turns.add(probe)
        for n in sorted(clip_turns):
            row=turns[n-1]
            wav=join_voice(decode(elora.command('speak',text=row['question'])['wav']),
                           decode(mac.command('speak',text=row['reply'])['wav']))
            (directory/f'{n}.wav').write_bytes(wav)
            row.update(audio=True,audio_sha256=sha(wav))
            save()
    return report


def check_boundaries():
    # Refuse extra credit, a mid-stream change of prior, or an attempt to
    # move to a new world without paying for the current question.
    options,reports,_=case(1)
    with peers() as (mac,elora,_):
        mac.command('witness',reports=reports)
        config=dict(budget=1,profile=PROFILE,options=options,model=model())
        elora.command('adaptive',round=dict(config,budget=2),expect_error=True)
        elora.command('adaptive',round=dict(config,explore=0),expect_error=True)
        initial=elora.command('adaptive',round=config)['status']
        elora.command('next-plans',round=dict(options=options),expect_error=True)
        elora.command('witness',reports=reports,expect_error=True)
        assert initial==elora.command('status')['status']
        learn(elora,mac,controls=True)
        after=elora.command('status')['status']
        assert after['spent']==1 and len(after['steps'])==1
        elora.command('request',expect_error=True)
        elora.command('adaptive',round=config,expect_error=True)
        elora.command('next-plans',round=config,expect_error=True)
        assert after==elora.command('status')['status']
        second=elora.command('next-plans',round=dict(options=case(2)[0]))['status']
        assert second['adaptive']['turn']==2 and second['spent']==0
        assert second['adaptive']['rates']==after['adaptive']['rates']


def check(selective):
    folder=PROOF/'selective' if selective else PROOF
    data=json.loads((folder/'trace.json').read_text())
    assert data['physical'] and data['switch_turn']==SWITCH
    mac,elora=data['devices']
    assert mac['arch']!=elora['arch'] and mac['author']!=elora['author']
    with peers() as pair:
        local=run(*pair,selective=selective)
    assert len(data['turns'])==len(data['transfers'])==data['extra_requests_rejected']==LENGTH
    for n,(row,exchange,expected) in enumerate(zip(data['turns'],data['transfers'],local['turns']),1):
        for k,v in expected.items():
            if k!='root':
                assert row[k]==v,(n,k,row[k],v)
        q,r=exchange['request'],exchange['response']
        scope=[0,*name_tokens(row['actor']),*name_tokens(row['role'])]
        assert q['sender']==elora['author'] and q['tokens']==[431,*scope]
        assert r['sender']==mac['author'] and row['root']==exchange['matching_root']
        name=row['person']
        fact=encode_event(('relation',2,row['actor'],'',name,row['role'],'')) if name else []
        assert r['tokens']==[432,*scope,int(bool(name)),*fact]
        if row.get('audio'):
            assert sha((folder/f'{n}.wav').read_bytes())==row['audio_sha256']
    print('Verified decisions, feedback, budget and audio on',LENGTH,'turns.')


class Replay(Handler):
    def do_GET(self):
        if not self.allowed():
            return self.respond({},403)
        if self.path=='/':
            return self.respond((ROOT/'adaptive.html').read_bytes())
        if self.path=='/replay':
            data=json.loads((PROOF/'trace.json').read_text())
            second=json.loads((PROOF/'selective'/'trace.json').read_text())
            return self.respond(dict(turns=data['turns'],switch_turn=SWITCH,profile=PROFILE,physical=True,
                                     selective_turns=second['turns'],
                                     results=json.loads((ROOT/'adaptive-results.json').read_text()),
                                     selective=json.loads((ROOT/'selective-results.json').read_text())))
        if self.path in self.server.clips:
            raw=self.server.clips[self.path].read_bytes()
            self.send_response(200)
            self.send_header('Content-Type','audio/wav')
            self.send_header('Content-Length',str(len(raw)))
            self.end_headers()
            return self.wfile.write(raw)
        return self.respond({},404)


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    commands=parser.add_subparsers(dest='mode',required=True)
    commands.add_parser('check')
    commands.add_parser('text').add_argument('--selective',action='store_true')
    demo=commands.add_parser('demo')
    demo.add_argument('--target',required=True)
    demo.add_argument('--selective',action='store_true')
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-root',required=True)
    demo.add_argument('--output',type=Path,required=True)
    serve=commands.add_parser('serve')
    serve.add_argument('--port',type=int,default=8182)
    args=parser.parse_args()
    if args.mode=='demo':
        args.curiosity=True
        with Circuit(args) as pair:
            run(pair.a,pair.b,dict(call=pair.call,pins=pair.pins),args.output,args.selective)
    elif args.mode=='text':
        with peers() as pair:
            run(*pair,selective=args.selective)
    elif args.mode=='check':
        check_boundaries()
        check(False)
        check(True)
    else:
        with HTTPServer(('127.0.0.1',args.port),Replay) as server:
            server.clips={'/audio/'+x.relative_to(PROOF).as_posix():x for x in PROOF.rglob('*.wav')}
            print(f'Adaptive curiosity at http://127.0.0.1:{server.server_port}/',flush=True)
            server.serve_forever()
