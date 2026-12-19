"""Grow a model when its monitor fails and teach the result through Fari."""
import argparse
from contextlib import ExitStack
from http.server import HTTPServer
import json
import os
from pathlib import Path
import uuid

from device import Device, sha
from discovery import ACTIONS, CHANNELS, dot, features, fit, read, tokens
import investigation as lab
from revision import command
from structure import extract

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'recursive-evidence'
OBSERVATIONS = ROOT/'recursive-observations.json'
FIELDS = ('program', 'weights', 'kit', 'tree', 'bits', 'verdict')
REPORT = ('stages', 'unresolved')
# There are 352 distinct three-slot threshold selections and 512 four-slot
# selections. Flatten repeated operators and ignore sibling order. Each
# selection has 8 or 52 trees respectively, including both root operators.
COUNTS = {2: 242, 3: 352*8, 4: 512*52}


def trial(args, x):
    with ExitStack() as stack:
        peers, links = {}, {}

        def start(name):
            # Only the learner receives an experimental condition. In
            # both arms the same blank planner starts on the second host.
            role = x['mode'] if name == 'learner' else name
            cmd = (command(args, 2, '--recursive-atlas') if name == 'atlas'
                   else [os.environ['TALK_MIND'], '--recursive-'+role])
            peers[name] = stack.enter_context(Device(name, cmd))

        def join(role):
            pair = [peers[k] for k in CHANNELS[role]]
            call, pins = uuid.uuid4().hex, [p.public for p in pair]
            for p in pair:
                p.command('join', role=role, call=call, peers=pins)
            links[role] = dict(circuit=dict(call=call, pins=pins), transfers=[])

        def deliver(role, sent):
            assert sent['role'] == role
            a, b = CHANNELS[role]
            reply = peers[b].command('receive', role=role, packet=sent['packet'])
            ack = peers[a].command('receive', role=role, packet=reply['packet'])
            lab.transfer(links[role], sent, reply, ack)
            return ack

        assert x['mode'] in ('frozen', 'adaptive')
        bench = x['bench']
        start('learner')
        start('scale')
        join('calibration')
        sensor = bench['sensor'].copy()
        switch = sensor.pop('switch')
        peers['scale'].command('load', n=256, seed=bench['seed'], sensor=sensor, switch=switch)
        trained = deliver('calibration', peers['learner'].command('start'))
        assert not trained.get('question')

        start('atlas')
        start('board')
        for role in ('checkpoint', 'board', 'scale'):
            join(role)
        ack = deliver('checkpoint', peers['atlas'].command('start'))
        # The scale gets the test load only after the checkpoint is frozen.
        peers['board'].command('load', kit=x['kit'])
        peers['scale'].command('load', masses=bench['masses'])
        for role in ('board', 'scale', 'scale', 'board'):
            ack = deliver(role, ack['question'])
        assert not ack.get('question')
        return dict(peers={k: p.info for k, p in peers.items()}, links=links, mode=x['mode'],
                    **{k: trained[k] for k in REPORT}, **{k: ack[k] for k in FIELDS})


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    runs = []
    for i, x in enumerate(json.loads(raw)['trials'], 1):
        run = trial(args, x)
        errors = [s['errors'] for s in run['stages']]
        print(i, run['mode'], errors, run['program'], run['bits'], run['verdict'], flush=True)
        runs.append(run)
    return dict(observations_sha256=sha(raw), runs=runs)


def active(program, mass, action):
    if program == [1]:
        return False
    stack, used = [], set()
    instructions = iter(program)
    for op in instructions:
        if op == 2:
            slot, minimum = next(instructions)-1, next(instructions)-1
            assert 0 <= slot < 5 and slot not in used
            assert minimum == 0 or (slot < 4 and minimum in (12, 16, 20))
            used.add(slot)
            stack.append(action[slot] != 0 and mass[slot] >= minimum)
        else:
            assert op in (3, 4) and len(stack) >= 2
            b, a = stack.pop(), stack.pop()
            stack.append((a and b) if op == 3 else (a != b))
    assert len(stack) == 1
    return stack[0]


def measure(sensor, mass, action):
    return read(sensor, mass, action) ^ int(active(sensor['switch'], mass, action))


def corrected(samples, program):
    return [(features(r['mass'], r['action']),
             1 if r['bit'] != active(program, r['mass'], r['action']) else -1)
            for r in samples]


def encode(program, w):
    return [524, 2, *program, 5, *(v+30001 for v in w)]


def monitor(samples, run):
    # The stage log is a local diagnostic. Independently refit each proposed
    # expression, reconstruct the grow/stop decisions, then check the signed
    # checkpoint against a fresh fit of the accepted expression on all rows.
    best, winner = None, None
    stages = run['stages']
    assert 1 <= len(stages) <= 3
    for size, stage in enumerate(stages, 2):
        if size > 2:
            assert run['mode'] == 'adaptive' and best > 10
        assert stage['size'] == size and stage['candidates'] == COUNTS[size]
        program = stage['program']
        if size == 2:
            assert len(program) in (1, 3, 7)
        else:
            assert len(program) == 4*size-1
        rows = corrected(samples, program)
        w = fit(rows[:192])
        errors = sum((dot(x, w) > 0) != (y > 0) for x, y in rows[192:])
        accept = best is None or errors <= best-4
        assert stage['errors'] == errors and stage['accepted'] is accept
        if accept:
            best, winner = errors, program
    assert run['unresolved'] is (best > 10)
    assert best <= 10 or run['mode'] == 'frozen' or len(stages) == 3
    assert run['program'] == winner
    return winner, fit(corrected(samples, winner))


def design(kit, program, w):
    def score(key, a):
        mass = kit['tare'] + [kit['weight']]
        mass[key] += 6
        base = dot(features(mass, a), w)
        return 1-base if active(program, mass, a) else base

    table = {a: [score(key, a) for key in range(4)] for a in ACTIONS}
    best = None
    for first, scores in table.items():
        leaves = margin = 0
        branches = []
        for branch in (0, 1):
            keys = [k for k, v in enumerate(scores) if int(v > 0) == branch]

            def merit(a):
                count = len({table[a][k] > 0 for k in keys})
                distance = sum(min(abs(scores[k]), abs(table[a][k])) for k in keys)
                return count, distance

            second = max((a for a in ACTIONS if a != first), key=merit)
            branches.append(list(second))
            count, dist = merit(second)
            leaves += count
            margin += dist
        if best is None or (leaves, margin) > best:
            best = leaves, margin
            tree = dict(first=list(first), next=branches, score=leaves)
    return tree, table


def reconstruct(x, run):
    peers, links = run['peers'], run['links']
    assert set(peers) == {'learner', 'atlas', 'board', 'scale'} and set(links) == set(CHANNELS)
    assert len({p['author'] for p in peers.values()}) == 4
    streams = {}
    for channel, (a, b) in CHANNELS.items():
        edge = dict(peers={'atlas': peers[a], channel: peers[b]}, links={channel: links[channel]})
        streams[channel] = lab.verify_links(edge, [channel], 'recursive')[channel]

    def exchange(role, request, response=None):
        tx = next(streams[role])
        assert tx['request']['tokens'] == request
        received = tx['response']['tokens']
        if response is not None:
            assert received == response
        return received

    bench, kit = x['bench'], x['kit']
    assert run['mode'] == x['mode'] and run['kit'] == kit and kit['weight'] == bench['masses'][4]
    batch = tuple(exchange('calibration', [511]))
    samples = extract(batch)
    assert all(s['bit'] == measure(bench['sensor'], s['mass'], s['action']) for s in samples)
    program, w = monitor(samples, run)
    assert run['weights'] == w and all(abs(v) <= 30000 for v in w)
    exchange('checkpoint', [523], encode(program, w))
    exchange('board', [515], [516, *kit['tare'], kit['weight'], kit['claim']+1])
    tree, table = design(kit, program, w)
    assert run['tree'] == tree
    counts, bits = [[1]*4], []
    for slot in (1, 2):
        a = tree['first'] if slot == 1 else tree['next'][bits[0]]
        bit = measure(bench['sensor'], bench['masses'], a)
        exchange('scale', [505, slot, *(z+2 for z in a)], [506, slot, bit+1])
        bits.append(bit)
        counts.append([n*int((score > 0) == bit) for n, score in zip(counts[-1], table[tuple(a)])])
    last, claim = counts[-1], kit['claim']
    pick = claim if last[claim] else last.index(1) if any(last) else -1
    exchange('board', [507, pick+2], [508, pick+2])
    assert run['bits'] == bits and run['verdict'] == dict(pick=pick, counts=counts)
    assert all(next(stream, None) is None for stream in streams.values())
    return samples


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    trials, runs = json.loads(raw)['trials'], data['runs']
    assert len(trials) == len(runs) == 5
    assert len({p['author'] for r in runs for p in r['peers'].values()}) == 20
    samples = [reconstruct(x, r) for x, r in zip(trials, runs)]
    assert trials[0]['bench'] == trials[1]['bench'] and runs[0]['kit'] == runs[1]['kit']
    assert samples[0] == samples[1] and runs[0]['stages'][0] == runs[1]['stages'][0]
    assert [r['mode'] for r in runs] == ['frozen'] + ['adaptive']*4
    assert runs[0]['program'] != runs[1]['program']
    assert runs[0]['weights'] != runs[1]['weights']
    print('Verified 60 signed Fari frames on 20 streams, five program transfers and ten tests.')


def explain(run):
    # Narrate the two separate logs after the trial. No key labels or
    # private instrument coefficients are needed to tell the story.
    stages, verdict = run['stages'], run['verdict']
    first = stages[0]['errors']
    intro = f'The first model missed {first} of 64 calibration checks. '
    if run['mode'] == 'frozen':
        intro += 'In this trial the learner had to keep that model. '
    elif len(stages) == 1:
        intro += 'That was within tolerance, so the learner stopped there. '
    else:
        for stage in stages[1:]:
            action = 'kept' if stage['accepted'] else 'rejected'
            intro += (f'With {stage["size"]} conditions it missed {stage["errors"]}. '
                      f'The learner {action} that change. ')
        if run['unresolved']:
            intro += 'The model still missed too many readings. '
    if verdict['pick'] < 0:
        return intro + 'No parcel fit both readings, so the receiver deferred.'
    pick = 'ABCD'[verdict['pick']]
    if sum(verdict['counts'][2]) != 1:
        return intro + f'Several parcels fit. The receiver chose parcel {pick}.'
    return intro + f'Using the model sent through Fari, the receiver found that only parcel {pick} fit both readings.'


def save(data, folder):
    from speech import Speech
    voice = Speech()
    folder.mkdir(parents=True, exist_ok=False)
    for i, run in enumerate(data['runs'], 1):
        run['narration'] = explain(run)
        clip = voice.say(run['narration'], 'af_heart')
        (folder/f'{i}.wav').write_bytes(clip)
        run['audio_sha256'] = sha(clip)
    (folder/'trace.json').write_text(json.dumps(data, indent=2)+'\n')


def replay():
    results = json.loads((ROOT/'recursive-results.json').read_text())
    inputs = json.loads(OBSERVATIONS.read_text())['trials']
    trace = json.loads((PROOF/'trace.json').read_text())
    keys = (*FIELDS, *REPORT, 'mode', 'narration', 'audio_sha256')
    runs = []
    for i, r in enumerate(trace['runs']):
        packets = tokens(r)
        runs.append(dict({k: r[k] for k in keys}, checkpoint=packets['checkpoint'][0][1],
                         calibration=extract(packets['calibration'][0][1]),
                         sensor=inputs[i]['bench']['sensor'], **results['replay']['trials'][i]))
    links = [link for run in trace['runs'] for link in run['links'].values()]
    holdout = json.loads((ROOT/'recursive-holdout.json').read_text())
    return dict(runs=runs, results=results, holdout=holdout, streams=len(links),
                frames=2*sum(len(link['transfers']) for link in links))


def check_controls(results):
    previous = json.loads((ROOT/'structure-results.json').read_text())['families']
    assert set(results['families']) == {'linear', 'composite', 'triple', 'mixed', 'four', 'five'}
    pooled = results['budget']
    totals = {'adaptive': 0, 'matched': 0}
    for name, family in results['families'].items():
        scores, growth = family['scores'], family['growth']
        if name in ('linear', 'composite', 'triple'):
            assert family['first_seed'] == previous[name]['first_seed']
            old = previous[name]['scores']['learned']
            assert all(old[k] == v for k, v in scores['prior'].items())
        for mode, row in scores.items():
            assert row['cases'] == (16384 if mode == 'disconnected' else 4096)
            assert row['checks'] == 2*row['cases']
            assert row['strict_correct'] <= row['correct'] <= row['strict_correct'] + row['deferred']
        assert scores['disconnected']['accuracy'] == .25
        assert 0 <= growth['opened_four'] <= growth['opened_three'] <= 128
        assert 0 <= growth['unresolved'] <= 128
        spent = 128*COUNTS[2] + growth['opened_three']*COUNTS[3] + growth['opened_four']*COUNTS[4]
        assert scores['adaptive']['candidates'] == spent
        assert scores['always']['candidates'] == 128*sum(COUNTS.values())
        for mode in totals:
            totals[mode] += scores[mode]['candidates']
    assert totals['adaptive'] == totals['matched']
    for mode in ('adaptive', 'matched', 'frozen', 'always', 'prior'):
        for metric in ('cases', 'correct', 'checks', 'bit_cases', 'bit_correct'):
            assert pooled[mode][metric] == sum(f['scores'][mode][metric] for f in results['families'].values())
    for mode, spent in totals.items():
        assert pooled[mode]['candidates'] == spent


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('recursive')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        peers = a['peers']
        assert peers['atlas']['system'] == 'linux' and peers['atlas']['arch'] == 'amd64'
        local = [p for name, p in peers.items() if name != 'atlas']
        assert all(p['system'] == 'darwin' and p['arch'] == 'arm64' for p in local)
        assert len({p['pid'] for p in local}) == 3
        assert tokens(a) == tokens(b) and all(a[k] == b[k] for k in (*FIELDS, *REPORT))
        assert a['narration'] == explain(b) and a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    page = replay()
    check_controls(page['results'])
    fresh = page['holdout']
    for name, family in fresh['families'].items():
        assert family['first_seed'] == page['results']['families'][name]['first_seed'] + 1_000_000
    for result in [fresh['aggregate'], *fresh['families'].values()]:
        split = result['by_warning']
        assert split['unresolved']['instruments'] == result['growth']['unresolved']
        for key in ('instruments', 'cases', 'correct', 'bit_correct', 'checks', 'functional', 'candidates'):
            assert sum(s.get(key, 0) for s in split.values()) == result['adaptive'][key]
        assert result['adaptive']['cases'] == result['frozen']['cases'] == 32 * result['instruments']
    assert (len(page['runs']), page['streams'], page['frames']) == (5, 20, 60)
    for r, x in zip(page['runs'], json.loads(OBSERVATIONS.read_text())['trials']):
        assert r['checkpoint'] == encode(r['program'], r['weights'])
        masses = r['kit']['tare'] + [r['kit']['weight']]
        masses[r['key']] += 6
        assert r['channel'] == 'working' and masses == x['bench']['masses']
    runs = page['runs']
    assert [r['verdict']['pick'] == r['key'] for r in runs] == [False, True, True, True, False]
    assert [r['unresolved'] for r in runs] == [True, False, False, False, True]
    assert [[s['accepted'] for s in r['stages']] for r in runs] == [
        [True], [True, True], [True, True, True], [True], [True, False, False]]
    print('Blind replay, monitor decisions, program refits, measurements and narration match.')


class Replay(lab.Replay):
    page = ROOT/'recursive.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8195)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('[1-5].wav')}
            server.clips['/model.wav'] = PROOF/'model.wav'
            print(f'Recursive model discovery at http://127.0.0.1:{server.server_port}/', flush=True)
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
