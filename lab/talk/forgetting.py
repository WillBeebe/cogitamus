"""Test three memory policies with exactly the same sequence of independent checks."""
import argparse
from fractions import Fraction
from functools import cache
from math import factorial
from http.server import HTTPServer
import json
from pathlib import Path

from device import sha
from discovery import ACTIONS, dot, features
import investigation as lab
from recursive import active
from skepticism import session
from uncertainty import packet

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'forgetting-evidence'
OBSERVATIONS = ROOT/'forgetting-observations.json'
CHANNELS = ('board', 'scale')
POLICIES = ('adaptive', 'full', 'four')


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    rounds = json.loads(raw)['rounds']
    assert len(rounds) == 64 and all(set(x) == {'lessons', 'checks'} for x in rounds)
    sessions = {}
    for mode in POLICIES:
        sessions[mode] = session(args, rounds, mode, 'forgetting')
        tally = [sum(i in d['picks'] for d in sessions[mode]['decisions']) for i in range(8)]
        print(mode, sum(tally), 'checks by teacher', tally, flush=True)
    return dict(observations_sha256=sha(raw), sessions=sessions)


@cache
def segments(bits):
    """Marginal likelihood of each possible final run length.

    Sum over earlier boundaries with an exact Beta(1,2) integral for each
    ordered segment. The first observed bit always starts the first run.
    A subsequent boundary has probability 1/10 per purchased check.
    """
    terms = []
    for size in range(1, len(bits)+1):
        flips = sum(bits[-size:])
        likelihood = Fraction(2*factorial(flips)*factorial(size-flips+1), factorial(size+2))
        prior = Fraction(9, 10)**(size-1)
        if size < len(bits):
            prior *= sum(segments(bits[:-size])) / 10
        terms.append(prior * likelihood)
    return tuple(terms)


def estimate(mode, history):
    """Return probability, oldest retained mass and mean suffix length in millionths."""
    def ppm(x):
        return int(1_000_000*x + Fraction(1, 2))

    def predict(values):
        return Fraction(1+sum(values), 3+len(values))

    if not history:
        return 333333, 0, 0
    if mode in ('full', 'four'):
        keep = history if mode == 'full' else history[-4:]
        return ppm(predict(keep)), ppm(len(keep) == len(history)), ppm(len(keep))
    assert mode == 'adaptive'
    terms = segments(tuple(history))
    total = sum(terms)
    p = sum(x*predict(history[-k:]) for k, x in enumerate(terms, 1))/total
    length = sum(k*x for k, x in enumerate(terms, 1))/total
    return ppm((9*p + predict([]))/10), ppm(terms[-1]/total), ppm(length)


def reconstruct(mode, rounds, data):
    """Recompute every request and reversal in order. Inspect only purchased
    rows until the signed verdict is checked, then update the two histories."""
    streams = lab.verify_links(data, CHANNELS, 'forgetting')

    def exchange(role, request, response):
        tx = next(streams[role])
        assert tx['request']['tokens'] == request and tx['response']['tokens'] == response

    history = [[] for _ in range(8)]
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
        picks = [(2*(i-1)+slot) % 8 for slot in range(2)]
        forecasts = [estimate(mode, h) for h in history]
        probability, retained, length = [list(values) for values in zip(*forecasts)]
        reverse = [p > 500000 for p in probability]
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
        want = dict(seen=list(map(len, history)), miss=list(map(sum, history)),
                    picks=picks, explore=False, reverse=reverse, disagree=disagree,
                    probability=probability, retained=retained, length=length)
        got = data['decisions'][i-1]
        assert got == want, (mode, i, got, want)
        for j in picks:
            history[j].append(reverse[j])
    assert all(len(h) == 16 for h in history)
    assert all(next(stream, None) is None for stream in streams.values())


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    assert set(data['sessions']) == set(POLICIES)
    for mode, item in data['sessions'].items():
        reconstruct(mode, json.loads(raw)['rounds'], item)
    print('Verified 1,536 signed frames on six streams, 384 purchases and 192 masks.')


def bookmarks(data):
    # Retrospective descriptions of observable events. The scorer and
    # private switch schedule are absent from the recording process.
    sessions = data['sessions']
    a, full, four = (sessions[mode]['decisions'] for mode in POLICIES)
    assert a[0]['picks'] == [0, 1]
    assert 2 not in a[34]['picks'] and not a[34]['reverse'][2] and four[34]['reverse'][2]
    assert [a[i]['disagree'][0] for i in (21, 25, 29, 33, 37)] == [True, True, False, True, True]
    assert 2 not in a[38]['picks'] and a[38]['reverse'][2] and not full[38]['reverse'][2]
    assert [a[i]['disagree'][0] for i in (35, 39)] == [False, False]
    assert 6 not in a[40]['picks'] and not a[40]['reverse'][6] and full[40]['reverse'][6]
    assert (a[63]['seen'][3], a[63]['miss'][3]) == (16, 0)
    assert 10_000_000 < a[63]['length'][3] < 11_000_000
    events = [
        (1, 1, 'Matched checks', 'I started with teachers one and two. All three sessions check the same two teachers each round. Only how we remember the answers changes.'),
        (35, 3, 'A slow response', 'Three of my last four checks on teacher three disagreed. A memory of four checks would reverse this model. I still gave enough weight to earlier agreements to keep it.'),
        (39, 3, 'Doubt returns', 'My latest check on teacher three disagreed again. Recent evidence now tips the balance. I reversed this model from memory. Counting every check equally would have kept it.'),
        (41, 7, 'Trust returns', 'My last two checks on teacher seven agreed. I kept this model as received. Counting the older disagreements equally would have reversed it.'),
        (64, 4, 'Steady evidence', 'All sixteen checks on teacher four agreed. My estimate of the current run was nearly eleven checks. I could keep using that evidence while changing my mind about other teachers.'),
    ]
    return [dict(round=i, teacher=j, title=title, narration=words) for i, j, title, words in events]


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
    return dict(results=json.loads((ROOT/'forgetting-results.json').read_text()),
                dynamics=json.loads((ROOT/'forgetting-dynamics.json').read_text()),
                holdout=json.loads((ROOT/'forgetting-holdout.json').read_text()),
                rounds=json.loads(OBSERVATIONS.read_text())['rounds'],
                sessions={mode: item['decisions'] for mode, item in trace['sessions'].items()},
                runs=trace['runs'], streams=len(links), frames=2*sum(len(x['transfers']) for x in links))


def check():
    trace = json.loads((PROOF/'trace.json').read_text())
    audit(trace)
    # Fresh processes run without any saved decisions, simulation labels,
    # expected outcomes or audio. They receive only the isolated input tapes.
    local = lab.blind_replay('forgetting')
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
    assert (page['frames'], page['streams']) == (1536, 6)
    # Compare the decisions against the benchmark only after blind replay.
    rows = page['results']['replay']
    assert len(rows) == 64
    for i, row in enumerate(rows):
        for mode in POLICIES:
            v = page['sessions'][mode][i]
            assert v == row[mode]
            assert v['disagree'] == [row['disagree'][j] for j in v['picks']]
    for name in ('results', 'holdout', 'dynamics'):
        design = page[name]['design']
        assert design['checks'] == 2 and design['teachers'] == 8
        for experiment in page[name]['scenarios'].values():
            for score in experiment['scores'].values():
                assert score['checks'] == 2*design['rounds']*design['schedules']
                assert score['cases'] == 4*design['instruments']*design['schedules']
                assert abs(score['accuracy']-score['correct']/score['cases']) < 0.000001
    for model in page['dynamics']['models'].values():
        for weights in [model['initial'], *model['transition']]:
            assert min(weights) >= 0 and abs(sum(weights) - 1) < 1e-7
        assert all(0 < value < 1 for value in model['emission'])
    print('Blind replay, paid checks, memory forecasts, reversals and all five recordings match.')


class Replay(lab.Replay):
    page = ROOT/'forgetting.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8198)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Adaptive forgetting at http://127.0.0.1:{server.server_port}/', flush=True)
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
