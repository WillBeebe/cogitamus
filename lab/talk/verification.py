"""Verify the choice of which stations to check and which settings to trust."""
import argparse
from fractions import Fraction
from http.server import HTTPServer
import json
import math
from pathlib import Path

import investigation as lab
from device import sha
from shared import MODEL

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'verification-evidence'
OBSERVATIONS = ROOT/'verification-observations.json'
# Historical receipts, current reference tape, check limit. The two
# interpretations of a copied bit share the same observable inputs.
RUNS = [(0, 0, 0), (0, 0, 2), (0, 1, 2), (0, 1, 2), (1, 0, 2)]
FOCUS = 3
FIELDS = ('budget', 'batch', 'prior', 'value', 'order', 'reference', 'posterior', 'alternate')


def inputs(bank, i):
    h, r, budget = RUNS[i]
    return dict(sensor=bank['sensor'], reference=dict(history=bank['histories'][h],
                answers=bank['references'][r], budget=budget))


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    bank = json.loads(raw)
    runs = []
    for i in range(len(RUNS)):
        run = lab.trial(args, None, model=MODEL, verification=inputs(bank, i))
        runs.append(run)
        print('Trial', i+1, 'checked', [j+1 for j in run['order']], 'of 8, station 4',
              'alternate' if run['alternate'][FOCUS] else 'original',
              'decision', MODEL['names'][run['result']['pick']], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def reconstruct(bank, i):
    """Independent exact calculation using the two possible reference results."""
    x = inputs(bank, i)
    ref = x['reference']
    assert len(ref['history']) == 128
    batch, priors, values, masks = inspect_board(x['sensor'], ref['history'])
    ranked = sorted(range(8), key=lambda j: -values[j])
    order = [j for j in ranked if values[j] > 0][:ref['budget']]
    receipts = [1+4*r['family']+2*r['default']+r['reference'] for r in ref['history']]
    archive = ([483], [484, ref['budget']+1, *receipts])
    return apply_checks(x, FOCUS, batch, priors, values, masks, order, archive)


def inspect_board(board, history):
    batch, priors, values, masks = [], [], [], []
    assert len(board['families']) == len(board['loads']) == len(board['views']) == 8
    for family, load, views in zip(board['families'], board['loads'], board['views']):
        votes = []
        masks.extend([family+1, load])
        for row in views:
            assert len(row) == 8 and set(row) <= {0, 1} and abs(sum(row)-4) >= 2
            votes.append(int(sum(row) >= 6))
            masks.append(1+sum(b << j for j, b in enumerate(row)))
        bit = votes[0]
        assert votes == [bit, bit, 1-bit, 1-bit]
        batch.append(dict(family=family, load=load, default=bit))
        receipt = [r['default'] != r['reference'] for r in history if r['family'] == family]
        rate = Fraction(1+sum(receipt), 2+len(receipt))
        p = min(Fraction(1), max(Fraction(0), (10*rate-1)/8))
        priors.append(p)
        # Expected accuracy after taking the better decision for each
        # possible reply, using the joint masses of the two hypotheses.
        with_check = (max(9*p, 1-p) + max(p, 9*(1-p)))/10
        values.append(load*(with_check-max(p, 1-p)))
    return batch, priors, values, masks


def apply_checks(x, focus, batch, priors, values, masks, order, archive):
    board, ref = x['sensor'], x['reference']
    assert len(ref['answers']) == 8 and len(set(order)) == len(order) <= ref['budget']
    seen, post = [-1]*8, priors.copy()
    for j in order:
        seen[j] = ref['answers'][j]
        assert seen[j] in (0, 1)
        likelihood = 9 if seen[j] != batch[j]['default'] else 1
        a, b = priors[j]*likelihood, (1-priors[j])*(10-likelihood)
        post[j] = a/(a+b)
    alt = [p > Fraction(1, 2) for p in post]
    mask = 1+sum(int(on) << j for j, on in enumerate(alt))
    plan = dict(batch=batch, budget=ref['budget'], order=order, reference=seen,
                alternate=alt, prior=priors, posterior=post, value=values)
    sensor = [([481], [482, *masks]), ([487, mask], [488, mask])]
    verification = [archive]
    verification.extend(([485, j+1], [486, j+1, seen[j]+1]) for j in order)
    return plan, sensor, verification, board['tapes'][int(alt[focus])]


def tokens(txs):
    return [(t['request']['tokens'], t['response']['tokens']) for t in txs]


def compare_fields(expected, actual, i):
    for key, value in expected.items():
        if key in ('prior', 'posterior', 'value', 'priority', 'dissent'):
            assert len(actual[key]) == len(value)
            assert all(math.isclose(x, y, rel_tol=0, abs_tol=1e-12)
                       for x, y in zip(value, actual[key])), (i, key)
        else:
            assert actual[key] == value, (i, key)


def verify_plan(expected, i, run, instrument, reference):
    plan, sensor, checks, _ = expected
    assert tokens(instrument) == sensor and tokens(reference) == checks
    compare_fields(plan, run, i)


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    bank = json.loads(raw)
    expected = [reconstruct(bank, i) for i in range(len(RUNS))]

    def verify(i, run, instrument, reference):
        verify_plan(expected[i], i, run, instrument, reference)

    lab.audit_runs(data, [e[3] for e in expected], model=MODEL,
                   sensor_audit=lambda _: '--verify-audit', verify_checks=verify)
    # The shared-reference failure and legitimate mirror are observationally identical.
    def visible(i):
        return [tokens(link['transfers']) for link in data['runs'][i]['links']]
    assert visible(2) == visible(3)


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('verification')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        arch = [(p['system'], p['arch']) for p in a['peers']]
        assert arch[1] == arch[3] != arch[2] == arch[5]
        for key in (*FIELDS, 'before', 'after'):
            assert a[key] == b[key], (i, key)
        assert [(s['index'], s['answer']) for s in a['steps']] == [
            (s['index'], s['answer']) for s in b['steps']]
        assert a['result']['pick'] == b['result']['pick']
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
        assert 17 in a['after'][2]['held']
        assert (16 in a['after'][2]['held']) == a['alternate'][FOCUS]
    runs = saved['runs']
    assert [r['order'] for r in runs] == [[], [3, 1], [3, 1], [3, 1], [7, 1]]
    assert [r['result']['pick'] for r in runs] == [1, 0, 1, 1, 0]
    print('Reproduced the allocation, paid observations, choices, corrections and narration digests.')


def replay():
    saved = json.loads((PROOF/'trace.json').read_text())
    bank = json.loads(OBSERVATIONS.read_text())
    # Read the case scorecard only for the display after all decisions.
    names = json.loads((ROOT/'verification-scorecard.json').read_text())
    assert len(names) == len(saved['runs']) == len(RUNS)
    assert names[0] == names[1] == names[3] == names[4] != names[2]
    runs = []
    for i, run in enumerate(saved['runs']):
        x = inputs(bank, i)
        runs.append(dict(lab.display_run(i, run), focus=FOCUS,
                         history=x['reference']['history'], views=x['sensor']['views'],
                         truth=MODEL['names'].index(names[i]), **{k: run[k] for k in FIELDS}))
    return dict(MODEL, prior=runs[0]['steps'][0]['before'], threshold=.9,
                runs=runs, results=json.loads((ROOT/'verification-results.json').read_text()))


def introduction(run):
    if not run['budget']:
        return 'I have no checks left. At station four, both settings look equally likely. I’ll keep the original.'
    if FOCUS not in run['order']:
        return 'Past checks favor the alternate at station four. I spent my two checks on stations eight and two.'
    side = 'alternate' if run['alternate'][FOCUS] else 'original'
    return ('I checked stations four and two. At station four, the reference agrees with the '
            + side + ' setting. I’ll use that one.')


class Replay(lab.Replay):
    page = ROOT/'verification.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8189)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Independent verification at http://127.0.0.1:{server.server_port}/', flush=True)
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
