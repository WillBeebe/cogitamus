"""Replay an unlabeled instrument log and audit its consequences independently."""
import argparse
from http.server import HTTPServer
import json
from math import floor
from pathlib import Path

import investigation as lab
from device import sha

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'calibration-evidence'
OBSERVATIONS = ROOT/'calibration-observations.json'
CHECKPOINTS = (0, 96, 192, 288)
CHANNELS = range(6)


def estimate(rows):
    """Recompute the fit in Python directly from pairwise mismatch counts."""
    if len(rows) < 24:
        tests = {t['origin']: t for t in lab.MODEL['tests']}
        return [tests[j+1]['accuracy'] for j in CHANNELS]
    rows = rows[-96:]
    n = len(rows)
    pairs = [[n-2*sum(r[i] != r[j] for r in rows) for j in CHANNELS] for i in CHANNELS]
    skills = [.5]*6
    for _ in range(24):
        previous = skills[:]
        for i in CHANNELS:
            others = [j for j in CHANNELS if i != j]
            a = 1.6 + sum(pairs[i][j]*previous[j] for j in others)
            b = 4 + n*sum(previous[j]**2 for j in others)
            skills[i] = (previous[i]+max(.02, min(.98, a/b)))/2
    return [floor(50*(1+x)+.5) for x in skills]


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    inputs = json.loads(raw)
    runs = []
    for n in CHECKPOINTS:
        run = lab.trial(args, inputs['slip'], inputs['rows'][:n])
        runs.append(run)
        print(n, 'calibration rows', run['ratings'],
              [lab.MODEL['tests'][s['index']]['label'] for s in run['steps']],
              'decision', run['result']['pick'], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    inputs = json.loads(raw)
    assert len(inputs['rows']) == CHECKPOINTS[-1]
    assert all(len(row) == 6 and all(bit in (0, 1) for bit in row) for row in inputs['rows'])

    def verify_log(index, run, tx):
        rows = inputs['rows'][:CHECKPOINTS[index]]
        assert run['rows'] == len(rows)
        assert tx['request']['tokens'] == [473]
        masks = [1+sum(value << j for j, value in enumerate(row)) for row in rows]
        assert tx['response']['tokens'] == [474, *masks]
        ratings = estimate(rows)
        assert run['ratings'] == ratings
        return [dict(t, accuracy=ratings[t['origin']-1]) if t['origin'] <= 6 else t
                for t in lab.MODEL['tests']]

    lab.audit_runs(data, [inputs['slip']]*len(CHECKPOINTS), verify_log)


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('calibration')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        assert a['peers'][1]['arch'] == a['peers'][3]['arch'] != a['peers'][2]['arch']
        for key in ('before', 'after', 'ratings', 'rows'):
            assert a[key] == b[key], (i, key)
        assert [(s['index'], s['answer']) for s in a['steps']] == [
            (s['index'], s['answer']) for s in b['steps']]
        assert a['result']['pick'] == b['result']['pick']
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    runs = saved['runs']
    assert [r['result']['pick'] for r in runs] == [1, -1, 0, 1]
    assert all(17 in r['after'][2]['held'] for r in runs)
    assert 16 in runs[2]['after'][2]['held'] and 15 not in runs[2]['after'][2]['held']
    print('Verified the ratings, choices, downstream plans and narration digests.')


def replay(proof=PROOF/'trace.json'):
    saved = json.loads(proof.read_text())
    rows = json.loads(OBSERVATIONS.read_text())['rows']
    history = [estimate(rows[:n]) for n in range(len(rows)+1)]
    scores = json.loads((ROOT/'calibration-scorecard.json').read_text())
    assert len(scores) == len(saved['runs']) == len(CHECKPOINTS)
    runs = []
    for i, run in enumerate(saved['runs']):
        assert run['ratings'] == history[run['rows']]
        runs.append(dict(lab.display_run(i, run), ratings=run['ratings'], rows=run['rows'],
                         truth=lab.MODEL['names'].index(scores[i])))
    return dict(lab.MODEL, prior=runs[0]['steps'][0]['before'], threshold=.9, runs=runs,
                history=history, readings=rows,
                results=json.loads((ROOT/'calibration-results.json').read_text()))


def introduction(run):
    n = run['rows']
    if n == 0:
        return 'No calibration readings yet. I’ll use the advertised ratings.'
    return (f"After {n} unlabeled checks, I estimate the seal reader is "
            f"{run['ratings'][1]} percent accurate.")


class Replay(lab.Replay):
    page = ROOT/'calibration.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8186)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Self-calibrating investigation at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not list(ROOT.glob('*-scorecard.json')) and not list(ROOT.glob('*-evidence'))
        assert not list(ROOT.glob('*-results.json')) and not (ROOT/'calibration_fixture.py').exists()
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
            lab.save(result, args.output, introduction)
