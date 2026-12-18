"""Cross-check learning through real signed peers against the simulator."""
import json
import math
from pathlib import Path
import subprocess

from collective import learn
from curious import KNOWN, OPTIONS, exercise, model, open_round, peers, tell
from device import sha
from event_dialogue import encode_event
from language import name_tokens


def signed_replay():
    # Only the random exploration draw crosses the training boundary. The
    # witness owns the answers. Fresh processes know nothing of earlier rounds
    # except for the learner's Beta counts, carried across by the harness.
    fixtures = subprocess.check_output(
        ['go','run','-mod=readonly','../curiosity/bench','-training-fixtures'],text=True)
    policy = {'counts': None}
    ledger = {}
    count, explorations, bits = 0, 0, 0.0
    for line in fixtures.splitlines():
        trial = json.loads(line)
        answers = trial.pop('witness')
        profile = trial['profile']
        with peers() as (mac, elora, _):
            for o,name in zip(trial['options'],answers):
                if name:
                    t = encode_event(('relation',2,o['actor'],'',name,o['role'],''))
                    assert mac.command('local',tokens=t)['answer']['state']=='recorded'
            before = elora.command('round',round=dict(trial,model=policy,train=True,budget=1))['status']
            i = before['next']
            assert 0 <= i < 4 and before['spent']==0 and before['model']==policy
            if trial['explore'] is not None:
                assert i == trial['explore']
                explorations += 1
            o = trial['options'][i]
            exchange = learn(elora,mac)
            state = elora.command('status')['status']
            assert state['next']==-1 and state['spent']==1 and len(state['steps'])==1
            assert exchange['request']['tokens']==[431,0,*name_tokens(o['actor']),*name_tokens(o['role'])]
            assert state['steps'][0]['person']==answers[i]
            gain = math.log2(len(o['names'])) if answers[i] else 0
            assert math.isclose(gain,state['steps'][0]['bits'])
            bits += gain
            n = ledger.setdefault(profile,{}).setdefault(o['role'],dict(hits=0,asks=0))
            n['asks'] += 1
            n['hits'] += int(bool(answers[i]))
            policy = state['model']
            assert policy['counts']==ledger
            count += 1
    assert count==1024 and policy==model()
    return dict(seed=1, fresh_signed_pairs=count, exploration_draws=explorations,
                training_bits=round(bits,6), same_final_counts=True)


def boundaries():
    cold = {'counts':None}
    with peers() as (mac,elora,_):
        state = open_round(elora,'cedar',0,cold)
        assert state['next']==-1
        elora.command('request',expect_error=True)
        elora.command('round',round=dict(profile='cedar',options=OPTIONS,budget=2),expect_error=True)
        assert elora.command('status')['status']==state
    with peers() as (mac,elora,_):
        tell(mac,2,'tom',status=1)
        tell(mac,0,'finn')
        tell(mac,0,'jack')
        tell(mac,1,'unexpected')
        # The one remaining role has no report. No question should earn
        # information for an uncertain, conflicting, off-list or empty reply.
        state = open_round(elora,'cedar',4,cold)
        for _ in range(4):
            learn(elora,mac,controls=True)
        after = elora.command('status')['status']
        assert after['spent']==4 and len({s['index'] for s in after['steps']})==4
        assert after['remaining_bits']==state['initial_bits'] and all(s['bits']==0 for s in after['steps'])
        assert after['model']==cold
        elora.command('request',expect_error=True)
    with peers() as (mac,elora,_):
        config = dict(profile='cedar',budget=1,options=OPTIONS)
        elora.command('round',round=dict(config,explore=1),expect_error=True)
        elora.command('round',round=dict(config,options=[OPTIONS[0],OPTIONS[0]]),expect_error=True)
        elora.command('round',round=dict(config,budget=-1),expect_error=True)
        open_round(elora,'cedar',1,cold)
        elora.command('local',tokens=encode_event(('relation',2,'kate','','rose','teammate','')),expect_error=True)
        request = elora.command('request')
        elora.command('request',expect_error=True)
        assert elora.command('status')['status']['spent']==1
        reply = mac.command('receive',packet=request['packet'])
        elora.command('receive',packet=reply['packet'])
        elora.command('request',expect_error=True)


def recordings():
    root = Path(__file__).parent/'curiosity-evidence'
    for label,profile,policy,k in [('cold','cedar','cold',2), ('learned','cedar','learned',2),
                                   ('birch','birch','learned',1)]:
        folder = root/label
        data = json.loads((folder/'trace.json').read_text())
        assert (profile,policy,k)==(data['profile'],data['policy'],data['budget'])
        assert data['options']==OPTIONS and data['extra_question_rejected']
        assert data['audio_sha256']==sha((folder/'conversation.wav').read_bytes())
        assert len(data['transfers'])==len(data['steps'])==k
        mac,elora = [d['author'] for d in data['devices']]
        assert mac!=elora and data['devices'][0]['arch']!=data['devices'][1]['arch']
        with peers() as pair:
            result, report = exercise(*pair,profile,policy,k)
        assert data['model']==report['model']
        assert math.isclose(result['remaining_bits'],data['remaining_bits'])
        for step,expected,t in zip(data['steps'],result['steps'],data['transfers']):
            for key in ('index','question','reply','summary','person'):
                assert step[key]==expected[key]
            for key in ('bits','rate'):
                assert math.isclose(step[key],expected[key])
            o=OPTIONS[step['index']]
            q,r=t['request'],t['response']
            scope=[0,*name_tokens(o['actor']),*name_tokens(o['role'])]
            assert q['sender']==elora and q['tokens']==[431,*scope] and r['sender']==mac
            assert step['root']==t['matching_root']
            name=KNOWN[profile].get(step['index'])
            fact=encode_event(('relation',2,o['actor'],'',name,o['role'],'')) if name else []
            assert r['tokens']==[432,*scope,int(bool(name)),*fact]
            if name:
                assert step['evidence'][-1]['source']=={'author':mac,'frame':r['id']}


def check():
    boundaries()
    recordings()
    print(json.dumps(signed_replay(),indent=2))
