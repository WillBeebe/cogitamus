"""Audit the paired captures, independent choice of probes and Fari corrections."""
import argparse
from http.server import HTTPServer
import json
from math import floor
from pathlib import Path

import investigation as lab
from device import sha

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'shared-evidence'
OBSERVATIONS = ROOT/'shared-observations.json'
MODEL = json.loads((ROOT/'shared-model.json').read_text())
READERS = range(8)
# Only the first run uses the independent-reader comparison. The last
# column points to the capture log served by the instrument, never Atlas.
RUNS = [('single', 0), ('active', 0), ('active', 0), ('active', 1), ('active', 0)]


def fit(pairs):
    """Independent calculation from differences and mismatches, using no truth."""
    assert len(pairs) == 192
    assert all(len(p) == 2 and all(len(v) == 8 and all(b in (0, 1) for b in v)
                                   for v in p) for p in pairs)
    n = 2*len(pairs)

    def estimate(cross):
        def signed(i, j):
            misses = sum(pair[k][i] != pair[k ^ cross][j] for pair in pairs for k in (0, 1))
            return n-2*misses

        products = [[signed(i, j) for j in READERS] for i in READERS]
        skills = [.5]*8
        for _ in range(24):
            old = skills[:]
            for i in READERS:
                peers = [j for j in READERS if j != i]
                a = 1.6+sum(products[i][j]*old[j] for j in peers)
                b = 4+n*sum(old[j]**2 for j in peers)
                skills[i] = (old[i]+max(.02, min(.98, a/b)))/2
        return [floor(50*(1+x)+.5) for x in skills]

    def score(i, j):
        if i == j:
            return 0
        return sum((a[i]-b[i])*(a[j]-b[j]) for a, b in pairs)/len(pairs)

    matrix = [[score(i, j) for j in READERS] for i in READERS]
    groups = []
    for i in READERS:
        reached = {i}
        stack = [i]
        while stack:
            k = stack.pop()
            for j in READERS:
                if j not in reached and matrix[k][j] >= .09:
                    reached.add(j)
                    stack.append(j)
        groups.append(min(reached)+1)
    return dict(group=groups, score=matrix, single=estimate(0), paired=estimate(1))


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    inputs = json.loads(raw)
    runs = []
    for (policy, index), tape in zip(RUNS, inputs['tapes']):
        panels = [view for pair in inputs['logs'][index] for view in pair]
        run = lab.trial(args, tape, panels, policy=policy, model=MODEL)
        runs.append(run)
        print(policy, 'groups', run['report']['group'],
              [MODEL['tests'][s['index']]['label'] for s in run['steps']],
              'decision', run['result']['pick'], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    inputs = json.loads(raw)
    assert len(inputs['logs']) == 2 and len(inputs['tapes']) == len(RUNS)
    assert inputs['tapes'][0] == inputs['tapes'][1]
    reports = [fit(pairs) for pairs in inputs['logs']]

    def verify_log(index, run, tx):
        mode, k = RUNS[index]
        assert run['mode'] == mode and run['report'] == reports[k]
        assert tx['request']['tokens'] == [473]
        masks = [1+sum(bit << j for j, bit in enumerate(view))
                 for pair in inputs['logs'][k] for view in pair]
        assert tx['response']['tokens'] == [474, *masks]
        # The wire audit checks physical origins. For the separate Bayesian
        # reconstruction, collapse detected components only in the active arm.
        ratings = reports[k]['paired' if mode == 'active' else 'single']
        groups = reports[k]['group'] if mode == 'active' else range(1, 9)
        return [dict(t, accuracy=ratings[t['origin']-1], origin=groups[t['origin']-1])
                for t in MODEL['tests']]

    lab.audit_runs(data, inputs['tapes'], verify_log, model=MODEL,
                   sensor_audit=lambda i: '--shared-'+RUNS[i][0]+'-audit')


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('shared')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        assert a['peers'][1]['arch'] == a['peers'][3]['arch'] != a['peers'][2]['arch']
        for key in ('before', 'after', 'report', 'mode'):
            assert a[key] == b[key], (i, key)
        assert [(s['index'], s['answer']) for s in a['steps']] == [
            (s['index'], s['answer']) for s in b['steps']]
        assert a['result']['pick'] == b['result']['pick']
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    runs = saved['runs']
    assert [r['result']['pick'] for r in runs] == [1, 0, -1, 1, -1]
    assert runs[0]['report'] == runs[1]['report']
    assert all(17 in r['after'][2]['held'] for r in runs)
    assert 16 in runs[1]['after'][2]['held'] and 15 not in runs[1]['after'][2]['held']
    print('Verified all five decisions, group assignments, recipient states and clip digests.')


def replay():
    saved = json.loads((PROOF/'trace.json').read_text())
    inputs = json.loads(OBSERVATIONS.read_text())
    scores = json.loads((ROOT/'shared-scorecard.json').read_text())
    assert len(scores) == len(saved['runs']) == len(RUNS)
    runs = []
    for i, run in enumerate(saved['runs']):
        pairs = inputs['logs'][RUNS[i][1]]
        runs.append(dict(lab.display_run(i, run), report=run['report'], mode=run['mode'],
                         pairs=pairs, truth=MODEL['names'].index(scores[i])))
    return dict(MODEL, prior=runs[0]['steps'][0]['before'], threshold=.9, runs=runs,
                results=json.loads((ROOT/'shared-results.json').read_text()))


def introduction(run):
    if run['mode'] == 'single':
        return 'I’ll treat each reader as independent.'
    if len(set(run['report']['group'])) == 8:
        return 'I found no readers changing together. I could still be missing a shared error.'
    return 'Six readers changed together. I’ll check the scale and the badge records.'


class Replay(lab.Replay):
    page = ROOT/'shared.html'
    payload = staticmethod(replay)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='mode', required=True)
    for mode in ['check', 'text', 'blind']:
        commands.add_parser(mode)
    commands.add_parser('audit').add_argument('trace', type=Path, nargs='?', default=PROOF/'trace.json')
    demo = commands.add_parser('demo')
    demo.add_argument('--target', required=True)
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-mind', required=True)
    demo.add_argument('--output', type=Path, required=True)
    commands.add_parser('serve').add_argument('--port', type=int, default=8187)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Shared errors at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not list(ROOT.glob('*-scorecard.json')) and not list(ROOT.glob('*-evidence'))
        assert not list(ROOT.glob('*-results.json')) and not list(ROOT.glob('*_fixture.py'))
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
            lab.save(result, args.output, introduction, MODEL)
