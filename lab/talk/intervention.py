"""Run Atlas's signed intervention protocol, then audit its choices without labels."""
import argparse
from http.server import HTTPServer
import json
from pathlib import Path

import investigation as lab
from device import sha
from shared import MODEL

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'intervention-evidence'
OBSERVATIONS = ROOT/'intervention-observations.json'
KNOBS = ['Illumination', 'Clock', 'Power', 'Readout']
# Only the isolated sensor receives the selected bank. The two policies
# in the first comparison run against the same potential measurements.
RUNS = [('passive', 0), ('experiment', 0), ('experiment', 1),
        ('experiment', 2), ('experiment', 0)]
FIELDS = ('mode', 'scores', 'chosen', 'applied', 'verdict')


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    banks = json.loads(raw)
    runs = []
    for policy, index in RUNS:
        run = lab.trial(args, None, policy=policy, model=MODEL, intervention=banks[index])
        runs.append(run)
        print(policy, run['scores'], run['verdict'], 'applied', run['applied'],
              'decision', run['result']['pick'], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def reconstruct(mode, bank):
    """Independent vote counts, choice of confirmation batch and setting."""
    def vote(row):
        assert len(row) == 8 and set(row) <= {0, 1}
        return 1 if sum(row) >= 6 else 0 if sum(row) <= 2 else None

    def reversals(target):
        a, b, *changes = map(vote, target)
        if a is not None and a == b:
            return [x is not None and x != a for x in changes]

    active = mode == 'experiment'
    screen = bank['screen' if active else 'repeats']
    assert len(screen) == 24 and all(len(t) == 6 for t in screen)
    votes = [responses for t in screen if (responses := reversals(t)) is not None]
    scores = [sum(row[j] for row in votes) for j in range(4)]
    chosen = scores.index(max(scores))+1
    check = chosen if active else 0
    confirmation = bank['confirmations'][check]
    assert len(confirmation) == 64 and all(len(t) == 4 for t in confirmation)
    stable = [responses for t in confirmation if (responses := reversals(t)) is not None]
    flips = sum(a for a, _ in stable)
    replicated = sum(a and b for a, b in stable)
    exposed = replicated >= 8 and replicated >= .75*flips
    verdict = dict(stable=len(stable), reversals=flips, replicated=replicated, exposed=exposed)
    plan = dict(mode=mode, scores=scores, chosen=chosen, applied=check if exposed else 0, verdict=verdict)
    return plan, screen, confirmation


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    banks = json.loads(raw)
    expected = [reconstruct(mode, banks[k]) for mode, k in RUNS]
    tapes = [banks[k]['tapes'][plan['applied']] for (_, k), (plan, _, _) in zip(RUNS, expected)]

    def masks(rows):
        return [1+sum(b << j for j, b in enumerate(row)) for target in rows for row in target]

    def verify_plan(i, run, txs):
        plan, screen, confirmation = expected[i]
        assert {key: run[key] for key in FIELDS} == plan
        active = plan['mode'] == 'experiment'
        sweep = [1, 2, 3, 4] if active else [0]*4
        check = plan['chosen'] if active else 0
        # Only one confirmation response may enter the instrument stream.
        assert [t['request']['tokens'] for t in txs] == [
            [475, 0, 0, *sweep], [477, check], [479, plan['applied']]]
        assert [t['response']['tokens'] for t in txs] == [
            [476, *masks(screen)], [478, check, *masks(confirmation)], [480, plan['applied']]]

    lab.audit_runs(data, tapes, model=MODEL, sensor_audit=lambda i: '--intervention-'+RUNS[i][0]+'-audit',
                   verify_plan=verify_plan)
    # Nonces, signatures and disposable identities differ. Compare the
    # complete visible evidence and actions, including downstream messages.
    def content(run):
        return [[[t[k]['tokens'] for k in ('request', 'response')]
                 for t in link['transfers']] for link in run['links']]
    assert content(data['runs'][1]) == content(data['runs'][4])


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('intervention')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        assert a['peers'][1]['arch'] == a['peers'][3]['arch'] != a['peers'][2]['arch']
        for key in (*FIELDS, 'before', 'after'):
            assert a[key] == b[key], (i, key)
        assert [(s['index'], s['answer']) for s in a['steps']] == [
            (s['index'], s['answer']) for s in b['steps']]
        assert a['result']['pick'] == b['result']['pick']
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    runs = saved['runs']
    assert [r['applied'] for r in runs] == [0, 3, 0, 0, 3]
    assert [r['result']['pick'] for r in runs] == [1, 0, 1, 1, 0]
    assert all(17 in r['after'][2]['held'] for r in runs)
    assert all(16 in runs[j]['after'][2]['held'] and 15 not in runs[j]['after'][2]['held']
               for j in (1, 4))
    print('Reproduced the interventions, answers, downstream revisions and narration digests.')


def replay():
    saved = json.loads((PROOF/'trace.json').read_text())
    banks = json.loads(OBSERVATIONS.read_text())
    # The scorecard is used only here, once all decisions are sealed.
    names = json.loads((ROOT/'intervention-scorecard.json').read_text())
    assert len(names) == len(saved['runs']) == len(RUNS)
    assert names[0] == names[1] != names[4], 'The mirror must reverse the reference answer'
    runs = []
    for i, run in enumerate(saved['runs']):
        mode, k = RUNS[i]
        plan, screen, confirmation = reconstruct(mode, banks[k])
        assert plan == {key: run[key] for key in FIELDS}
        runs.append(dict(lab.display_run(i, run), screen=screen, confirmation=confirmation,
                         truth=MODEL['names'].index(names[i]), **plan))
    return dict(MODEL, knobs=KNOBS, prior=runs[0]['steps'][0]['before'], threshold=.9,
                runs=runs, results=json.loads((ROOT/'intervention-results.json').read_text()))


def introduction(run):
    if run['mode'] == 'passive':
        return 'I repeated the measurements without changing the conditions.'
    knob = KNOBS[run['chosen']-1].lower()
    if run['applied']:
        return f"Changing the {knob} reversed the readings on both alternatives. I’ll try the first one."
    if max(run['scores']):
        return f"Changing the {knob} gave a different result, but the second setting failed to repeat it. I’ll keep the original."
    return 'No change gave a repeatable reversal. I’ll keep the original settings.'


class Replay(lab.Replay):
    page = ROOT/'intervention.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8188)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Active experimentation at http://127.0.0.1:{server.server_port}/', flush=True)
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
