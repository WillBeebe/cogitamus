"""Two checks for eight lessons. Live peers never receive scores or hidden labels."""
import argparse
from contextlib import ExitStack
from fractions import Fraction
from http.server import HTTPServer
import json
import os
from pathlib import Path
import uuid

from device import Device, sha
from discovery import ACTIONS, dot, features
import investigation as lab
from recursive import active
from revision import command
from uncertainty import packet

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'skepticism-evidence'
OBSERVATIONS = ROOT/'skepticism-observations.json'
CHANNELS = ('board', 'scale')
POLICIES = ('learn', 'count')


def session(args, rounds, mode, dialect='skepticism'):
    """Relay signed requests for either study. Only the learner chooses a mask."""
    assert dialect in ('skepticism', 'forgetting')
    prefix = '--'+dialect+'-'
    result = 'memory' if dialect == 'forgetting' else 'verdict'
    with ExitStack() as stack:
        atlas = stack.enter_context(Device('Atlas', command(args, 2, prefix+mode)))
        peers, links = {}, {}
        for role in CHANNELS:
            cmd = [os.environ['TALK_MIND'], prefix+role]
            peer = peers[role] = stack.enter_context(Device(role, cmd))
            call, pins = uuid.uuid4().hex, [atlas.public, peer.public]
            for end in (atlas, peer):
                end.command('join', role=role, call=call, peers=pins)
            links[role] = dict(circuit=dict(call=call, pins=pins), transfers=[])
        peers['board'].command('load', lessons=[x['lessons'] for x in rounds])
        peers['scale'].command('load', checks=[x['checks'] for x in rounds])
        decisions = []
        for i in range(1, 65):
            send = atlas.command('start')
            paid = set()
            for slot, role in enumerate(('board', 'scale', 'scale', 'board')):
                assert send['role'] == role
                request = send['frame']['tokens']
                if role == 'scale':
                    assert len(request) == 4 and request[:3] == [531, i, slot]
                    assert 1 <= request[3] <= 8 and request[3] not in paid
                    paid.add(request[3])
                else:
                    assert request[:2] == [529 if slot == 0 else 533, i]
                response = peers[role].command('receive', packet=send['packet'])
                ack = atlas.command('receive', packet=response['packet'])
                lab.transfer(links[role], send, response, ack)
                if slot < 3:
                    send = ack['question']
                else:
                    assert 'question' not in ack
                    decisions.append(ack[result])
        return dict(peers=dict(atlas=atlas.info, **{k: p.info for k, p in peers.items()}),
                    links=links, decisions=decisions)


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    rounds = json.loads(raw)['rounds']
    assert len(rounds) == 64 and all(set(x) == {'lessons', 'checks'} for x in rounds)
    sessions = {}
    for mode in POLICIES:
        sessions[mode] = session(args, rounds, mode)
        tally = [sum(i in d['picks'] for d in sessions[mode]['decisions']) for i in range(8)]
        print(mode, sum(tally), 'checks by teacher', tally, flush=True)
    return dict(observations_sha256=sha(raw), sessions=sessions)


def selection(mode, index, lessons, seen, miss):
    if mode == 'count':
        return False, sorted(range(8), key=lambda j: -lessons[j]['misses'])[:2]

    def priority(j):
        p = Fraction(1+miss[j], 3+seen[j])
        return -min(p, 1-p), seen[j], j

    explore = index % 2 == 0
    picks = [index//2 % 8] if explore else []
    order = sorted((j for j in range(8) if j not in picks), key=priority)
    return explore, (picks + order)[:2]


def reconstruct(mode, rounds, data):
    """Recompute every request and reversal in order. Inspect only purchased
    rows until the signed verdict is checked, then update the two histories."""
    streams = lab.verify_links(data, CHANNELS, 'skepticism')

    def exchange(role, request, response):
        tx = next(streams[role])
        assert tx['request']['tokens'] == request and tx['response']['tokens'] == response

    seen, miss = [0]*8, [0]*8
    assert len(data['decisions']) == len(rounds) == 64
    for i, item in enumerate(rounds, 1):
        lessons = item['lessons']
        assert len(lessons) == len(item['checks']) == 8
        batch = [530, i]
        for lesson in lessons:
            assert 0 <= lesson['misses'] <= 64
            t = packet(lesson)
            batch.extend([len(t), *t])
        exchange('board', [529, i], batch)
        explore, picks = selection(mode, i-1, lessons, seen, miss)
        reverse = [2*(1+m) > 3+n for m, n in zip(miss, seen)]
        disagree = []
        for k, j in enumerate(picks, 1):
            model, row = lessons[j]['model'], item['checks'][j]
            mass, action, bit = row['mass'], row['action'], row['bit']
            assert all(8 <= m <= 24 for m in mass[:4]) and 1 <= mass[4] <= 6
            assert tuple(action) in ACTIONS and bit in (0, 1)
            exchange('scale', [531, i, k, j+1], [532, i, k, j+1, *mass, *(x+2 for x in action), bit+1])
            base = dot(features(mass, action), model['weights'])
            prediction = (base > 0) ^ active(model['program'], mass, action)
            reverse[j] = prediction != bit
            disagree.append(reverse[j])
        mask = 1 + sum(1 << j for j in range(8) if reverse[j])
        exchange('board', [533, i, mask], [534, i, mask])
        assert data['decisions'][i-1] == dict(seen=seen, miss=miss, picks=picks, explore=explore,
                                               reverse=reverse, disagree=disagree), (mode, i)
        for j in picks:
            seen[j] += 1
            miss[j] += int(reverse[j])
    assert sum(seen) == 128 and all(next(stream, None) is None for stream in streams.values())


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    assert set(data['sessions']) == set(POLICIES)
    for mode, item in data['sessions'].items():
        reconstruct(mode, json.loads(raw)['rounds'], item)
    print('Verified 1,024 signed frames on four streams, 256 purchases and all 128 masks.')


def bookmarks(data):
    # Retrospective explanations. None of these statements requires a hidden label.
    d = data['sessions']['learn']['decisions']
    assert d[0]['picks'] == [0, 1] and d[0]['disagree'] == [False, True]
    lessons = json.loads(OBSERVATIONS.read_text())['rounds'][4]['lessons']
    assert d[4]['picks'][0] == 2 and lessons[2]['misses'] == 0 and d[4]['disagree'][0]
    assert (d[5]['miss'][1], d[5]['seen'][1]) == (4, 5)
    assert 1 not in d[5]['picks'] and d[5]['reverse'][1]
    assert d[32]['explore'] and d[32]['picks'][0] == 0 and not d[32]['disagree'][0]
    assert (d[32]['miss'][0], d[32]['seen'][0]) == (0, 2)
    assert sum(j in row['picks'] for row in d for j in (1, 2)) == 89
    assert d[-1]['picks'] == [1, 2] and d[-1]['disagree'] == [True, True]
    events = [
        (1, 'Two checks', 'Eight teachers sent me models. I could check just two. The first model agreed with the balance. The second predicted the opposite.'),
        (5, 'Zero misses', 'Teacher three reported zero mistakes in sixty four checks. My independent reading disagreed. I reversed the model for this round.'),
        (6, 'A remembered reversal', 'Four of my five checks on teacher two disagreed. I reversed that model from memory and spent both checks elsewhere.'),
        (33, 'A fresh look', 'Both of my earlier checks on teacher one agreed. I used a scheduled visit to check again. This model agreed too.'),
        (64, 'Where checks went', 'I spent both final checks on teachers two and three. Their histories were unpredictable. Together, they received eighty nine of my hundred and twenty eight checks.'),
    ]
    return [dict(round=i, title=title, narration=words) for i, title, words in events]


def save(data, folder):
    from speech import Speech
    voice = Speech()
    folder.mkdir(parents=True, exist_ok=False)
    data['runs'] = bookmarks(data)
    for i, run in enumerate(data['runs'], 1):
        clip = voice.say(run['narration'], 'af_heart')
        (folder/f'{i}.wav').write_bytes(clip)
        run['audio_sha256'] = sha(clip)
    (folder/'trace.json').write_text(json.dumps(data, indent=2)+'\n')


def replay():
    trace = json.loads((PROOF/'trace.json').read_text())
    links = [link for session in trace['sessions'].values() for link in session['links'].values()]
    return dict(results=json.loads((ROOT/'skepticism-results.json').read_text()),
                recency=json.loads((ROOT/'skepticism-recency.json').read_text()),
                holdout=json.loads((ROOT/'skepticism-holdout.json').read_text()),
                rounds=json.loads(OBSERVATIONS.read_text())['rounds'],
                sessions={mode: item['decisions'] for mode, item in trace['sessions'].items()},
                runs=trace['runs'], streams=len(links), frames=2*sum(len(x['transfers']) for x in links))


def check():
    trace = json.loads((PROOF/'trace.json').read_text())
    audit(trace)
    # Fresh processes run without any saved decisions, simulation labels,
    # expected outcomes or audio. They receive only the isolated input tapes.
    local = lab.blind_replay('skepticism')
    audit(local)
    for mode, item in trace['sessions'].items():
        peers = item['peers']
        assert peers['atlas']['system'] == 'linux'
        assert peers['board']['system'] == peers['scale']['system'] == 'darwin'
        assert peers['board']['pid'] != peers['scale']['pid']
        assert item['decisions'] == local['sessions'][mode]['decisions']
    assert len(trace['runs']) == len(bookmarks(trace)) == 5
    for i, mark in enumerate(bookmarks(trace), 1):
        mark['audio_sha256'] = sha((PROOF/f'{i}.wav').read_bytes())
        assert mark == trace['runs'][i-1]
    page = replay()
    assert (page['frames'], page['streams']) == (1024, 4)
    # Compare the decisions against the benchmark only after blind replay.
    rows = page['results']['replay']
    assert len(rows) == 64
    for i, row in enumerate(rows):
        for mode in POLICIES:
            v = page['sessions'][mode][i]
            assert v == row[mode]
            assert v['disagree'] == [row['disagree'][j] for j in v['picks']]
    for name in ('results', 'holdout', 'recency'):
        design = page[name]['design']
        assert design['checks'] == 2 and design['teachers'] == 8
        for experiment in page[name]['scenarios'].values():
            for policy, score in experiment['scores'].items():
                budget = dict(trust=0, all=8).get(policy, 2)
                assert score['checks'] == budget*design['rounds']*design['schedules']
    print('Blind replay, paid checks, rankings, reversals and all five recordings match.')


class Replay(lab.Replay):
    page = ROOT/'skepticism.html'
    payload = staticmethod(replay)

    def do_GET(self):
        if self.path == '/trace.json' and self.allowed():
            return self.respond(json.loads((PROOF/'trace.json').read_text()))
        return super().do_GET()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='mode', required=True)
    for key in ['check', 'text', 'blind']:
        commands.add_parser(key)
    commands.add_parser('audit').add_argument('trace', type=Path, nargs='?', default=PROOF/'trace.json')
    demo = commands.add_parser('demo')
    demo.add_argument('--target', required=True)
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-mind', required=True)
    demo.add_argument('--output', type=Path, required=True)
    commands.add_parser('serve').add_argument('--port', type=int, default=8197)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Independent skepticism at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not PROOF.exists() and not list(ROOT.glob('*-results.json'))
        assert not list(ROOT.glob('*-holdout.json')) and not list(ROOT.glob('*-scorecard.json'))
        with (ROOT/'blind.json').open('x') as output:
            json.dump(collect(args), output)
    elif args.mode == 'check':
        check()
    elif args.mode == 'audit':
        audit(json.loads(args.trace.read_text()))
    else:
        result = collect(args)
        audit(result)
        if args.mode == 'demo':
            save(result, args.output)
