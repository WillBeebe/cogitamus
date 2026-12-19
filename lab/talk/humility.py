"""A counterfactual can buy a real observation. It cannot become one."""
import argparse
from fractions import Fraction
from http.server import HTTPServer
import json
from pathlib import Path

from device import sha
import investigation as lab
import verification as checklab
from shared import MODEL

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'humility-evidence'
OBSERVATIONS = ROOT/'humility-observations.json'
RUNS = [('greedy', 0), ('humble', 0), ('humble', 1), ('fill', 2), ('humble', 2)]
FOCUS = 2
EXTRA = ('support', 'priority', 'dissent', 'reason')


def purchases(run):
    # Reconstruct shift 9 from its two signed streams. Only actual reference
    # replies can become history for shift 10. The prior and all unbought
    # bits are deliberately absent.
    txs = run['links'][4]['transfers'][1:]
    paid = []
    for tx in txs:
        op, station, answer = tx['response']['tokens']
        assert op == 486 and tx['request']['tokens'] == [485, station]
        x = run['batch'][station-1]
        paid.append(dict(family=x['family'], default=x['default'], reference=answer-1))
    return paid


def inputs(bank, i, runs):
    mode, index = RUNS[i]
    x = bank['shifts'][index]
    past = bank['other'] if index == 2 else bank['past']
    if index == 1:
        past = past + [purchases(runs[1])]
    return dict(sensor=x['sensor'], schedule=mode,
                reference=dict(past=past, budget=2, answers=x['answers']))


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    bank = json.loads(raw)
    runs = []
    for i, (mode, _) in enumerate(RUNS):
        run = lab.trial(args, None, model=MODEL, verification=inputs(bank, i, runs))
        runs.append(run)
        print(i+1, mode, [(j+1, run['reflection']['reason'][j]) for j in run['order']],
              'station 3 P(alternate)', round(run['posterior'][FOCUS], 4),
              'decision', MODEL['names'][run['result']['pick']], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def display(data):
    bank = json.loads(OBSERVATIONS.read_text())
    names = json.loads((ROOT/'humility-scorecard.json').read_text())
    assert len(names) == len(data['runs']) == len(RUNS)
    assert names[0] == names[1] != names[2] and names[3] == names[4]
    runs = []
    for i, run in enumerate(data['runs']):
        x = inputs(bank, i, data['runs'])
        past = x['reference']['past']
        runs.append(dict(lab.display_run(i, run), focus=FOCUS, past=past, mode=x['schedule'],
                         history=[r for row in past for r in row], views=x['sensor']['views'],
                         truth=MODEL['names'].index(names[i]), **{k: run[k] for k in checklab.FIELDS},
                         **{k: run['reflection'][k] for k in EXTRA}))
    return dict(MODEL, prior=runs[0]['steps'][0]['before'], threshold=.9,
                runs=runs, results=json.loads((ROOT/'humility-results.json').read_text()))


def replay():
    return display(json.loads((PROOF/'trace.json').read_text()))


def reconstruct(x):
    """Independent enumeration of each family's one-receipt alternatives."""
    ref, mode = x['reference'], x['schedule']
    past = ref['past']
    active = past[-16:] if mode == 'humble' else past
    history = [r for row in active for r in row]
    batch, prior, value, masks = checklab.inspect_board(x['sensor'], history)
    support, dissent = [], []
    for j, station in enumerate(batch):
        group = [r for r in history if r['family'] == station['family']]
        support.append(len(group))
        alt = sum(r['default'] != r['reference'] for r in group)
        # Re-evaluate the two possible counts, omitting impossible changes.
        # A hypothetical reply never participates in posterior inference.
        gains = [Fraction(0)]
        if value[j] == 0:
            for changed in (alt-1, alt+1):
                if 0 <= changed <= len(group):
                    rate = Fraction(changed+1, len(group)+2)
                    p = (10*rate-1)/8
                    gains.append(station['load']*(min(p, 1-p)-Fraction(1, 10)))
        dissent.append(max(gains))
    priority = [max(a, b) for a, b in zip(value, dissent)] if mode == 'humble' else value
    order = sorted((j for j in range(8) if priority[j] > 0),
                   key=lambda j: -priority[j])[:ref['budget']]
    reason = ['skip']*8
    for j in order:
        reason[j] = 'gain' if value[j] else 'challenge'
    if mode != 'greedy':
        for j in sorted(range(8), key=lambda j: -batch[j]['load']):
            if j not in order and len(order) < ref['budget']:
                order.append(j)
                reason[j] = 'fill'
    archive = [490, ref['budget']+1, len(past)+1]
    for row in past:
        assert len(row) <= 2
        archive.append(1+len(row))
        archive.extend(1+4*r['family']+2*r['default']+r['reference'] for r in row)
    expected = checklab.apply_checks(x, FOCUS, batch, prior, value, masks, order, ([489], archive))
    reflection = dict(prior=prior, value=value, order=order, support=support,
                      dissent=dissent, priority=priority, reason=reason)
    return expected, reflection


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    bank = json.loads(raw)
    expected = [reconstruct(inputs(bank, i, data['runs'])) for i in range(len(RUNS))]

    def verify(i, run, instrument, reference):
        plan, reflection = expected[i]
        checklab.verify_plan(plan, i, run, instrument, reference)
        checklab.compare_fields(reflection, run['reflection'], i)

    lab.audit_runs(data, [e[0][3] for e in expected], model=MODEL,
                   sensor_audit=lambda i: '--humility-'+RUNS[i][0]+'-audit',
                   reference_audit='--humility-reference-audit', verify_checks=verify)
    runs = data['runs']
    # Controls share their evidence before the first choice.
    for a, b in [(0, 1), (3, 4)]:
        for link in (3, 4):
            first = checklab.tokens(runs[a]['links'][link]['transfers'][:1])
            assert first == checklab.tokens(runs[b]['links'][link]['transfers'][:1])
        assert runs[a]['prior'] == runs[b]['prior']


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('humility')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        arch = [(p['system'], p['arch']) for p in a['peers']]
        assert arch[1] == arch[3] != arch[2] == arch[5]
        for key in (*checklab.FIELDS, 'reflection', 'before', 'after'):
            assert a[key] == b[key], (i, key)
        assert [checklab.tokens(t['transfers']) for t in a['links']] == [
            checklab.tokens(t['transfers']) for t in b['links']]
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
        assert 17 in a['after'][2]['held']
        assert (16 in a['after'][2]['held']) == a['alternate'][FOCUS]
    runs = saved['runs']
    assert [r['order'] for r in runs] == [[], [2, 4], [2, 0], [2, 4], [0, 1]]
    assert [r['result']['pick'] for r in runs] == [1, 1, 1, 0, 1]
    assert runs[1]['prior'][FOCUS] == 1/12 and runs[2]['prior'][FOCUS] == 11/32
    # Connect the signed replay to the exact simulated history.
    replayed = replay()['results']['replay']['shifts']
    for i, j in enumerate((8, 8, 9)):
        record = replayed[j][RUNS[i][0]]
        assert runs[i]['order'] == record['order']
        assert abs(runs[i]['prior'][FOCUS] - record['prior']) < 1e-6
    print('Reproduced real purchases, hypothetical rankings, next-shift learning and delivery decisions.')


def introduction(run):
    if not run['order']:
        return 'I expect no check to change my mind. I’ll keep both checks.'
    if run['reflection']['reason'][FOCUS] == 'challenge':
        return 'I challenged two beliefs based on just four earlier checks. Both replies disagreed. I still slightly favor the original setting.'
    if run['reflection']['support'][FOCUS] == 6:
        return 'I remembered both disagreements. The next check at station three supports the original setting.'
    if FOCUS in run['order']:
        return 'I checked station three. The reference favors the alternate setting, so I’ll use it.'
    return 'I spent both checks challenging strong beliefs elsewhere. I have no check left for station three.'


class Replay(lab.Replay):
    page = ROOT/'humility.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8190)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Intellectual humility at http://127.0.0.1:{server.server_port}/', flush=True)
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
