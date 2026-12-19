"""Teach a cold planner a Fari predicate and eleven fitted weights."""
import argparse
from contextlib import ExitStack
from functools import lru_cache
from http.server import HTTPServer
import json
import os
from pathlib import Path
import uuid

from device import Device, sha
from discovery import ACTIONS, CHANNELS, dot, features, fit, read, tokens
import investigation as lab
from revision import command

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'structure-evidence'
OBSERVATIONS = ROOT/'structure-observations.json'
FIELDS = ('gate', 'weights', 'kit', 'tree', 'bits', 'verdict')


def trial(args, x):
    with ExitStack() as stack:
        peers, links = {}, {}

        def start(name):
            # Only the learner receives an experimental condition. In
            # both arms the same blank planner starts on the second host.
            role = 'linear' if name == 'learner' and x['mode'] == 'linear' else name
            cmd = (command(args, 2, '--structure-atlas') if name == 'atlas'
                   else [os.environ['TALK_MIND'], '--structure-'+role])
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

        assert x['mode'] in ('linear', 'search')
        bench = x['bench']
        start('learner')
        start('scale')
        join('calibration')
        sensor = bench['sensor'].copy()
        gate = sensor.pop('gate')
        peers['scale'].command('load', n=256, seed=bench['seed'], sensor=sensor, gate=gate)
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
                    **{k: ack[k] for k in FIELDS})


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    runs = []
    for i, x in enumerate(json.loads(raw)['trials'], 1):
        run = trial(args, x)
        print(i, run['mode'], run['gate'], run['bits'], run['verdict'], flush=True)
        runs.append(run)
    return dict(observations_sha256=sha(raw), runs=runs)


def active(gate, mass, action):
    def test(atom):
        i = atom['slot']
        return action[i] != 0 and mass[i] >= atom['min']

    op = gate['op']
    if op == 'none':
        return False
    if op == 'one':
        return test(gate['a'])
    assert op in ('and', 'xor')
    a, b = test(gate['a']), test(gate['b'])
    return (a and b) if op == 'and' else (a != b)


def measure(sensor, mass, action):
    return read(sensor, mass, action) ^ int(active(sensor['gate'], mass, action))


def candidates():
    atoms = [dict(slot=i, min=t) for i in range(5)
             for t in ([0] if i == 4 else [0, 12, 16, 20])]
    zero = atoms[0]
    yield dict(op='none', a=zero, b=zero), 0
    for a in atoms:
        yield dict(op='one', a=a, b=zero), 1
    for a in atoms:
        for b in atoms:
            if a['slot'] < b['slot']:
                for op in ('and', 'xor'):
                    yield dict(op=op, a=a, b=b), 2


def extract(t):
    assert len(t) == 11*256+1 and t[0] == 512
    samples = []
    for i in range(1, len(t), 11):
        mass = t[i:i+5]
        a = tuple(v-2 for v in t[i+5:i+10])
        bit = t[i+10]-1
        assert all(8 <= v <= 24 for v in mass[:4]) and 1 <= mass[4] <= 6
        assert a in ACTIONS and bit in (0, 1)
        samples.append(dict(mass=list(mass), action=list(a), bit=bit))
    return samples


def corrected(samples, gate):
    return [(features(r['mass'], r['action']),
             1 if r['bit'] != active(gate, r['mass'], r['action']) else -1)
            for r in samples]


@lru_cache(maxsize=4)
def rank(batch):
    # Cache only by the exact signed contents. Search has no sensor
    # settings, candidate keys, observed test bits or score labels.
    samples = extract(batch)
    ranked = []
    for gate, size in candidates():
        rows = corrected(samples, gate)
        w = fit(rows[:192])
        errors = sum((dot(x, w) > 0) != (y > 0) for x, y in rows[192:])
        ranked.append(dict(gate=gate, errors=errors, cost=errors+2*size))
    return sorted(ranked, key=lambda r: r['cost'])


def encode(g, w):
    def atom(x):
        return [2, x['slot']+1, x['min']+1]

    program = [1] if g['op'] == 'none' else atom(g['a'])
    if g['op'] in ('and', 'xor'):
        program += atom(g['b']) + [3 if g['op'] == 'and' else 4]
    return [524, 1, *program, 5, *(v+30001 for v in w)]


def design(kit, gate, w):
    def score(key, a):
        mass = kit['tare'] + [kit['weight']]
        mass[key] += 6
        base = dot(features(mass, a), w)
        return 1-base if active(gate, mass, a) else base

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
        streams[channel] = lab.verify_links(edge, [channel], 'structure')[channel]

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
    gate = next(candidates())[0] if x['mode'] == 'linear' else rank(batch)[0]['gate']
    w = fit(corrected(samples, gate))
    assert run['gate'] == gate and run['weights'] == w and all(abs(v) <= 30000 for v in w)
    exchange('checkpoint', [523], encode(gate, w))
    exchange('board', [515], [516, *kit['tare'], kit['weight'], kit['claim']+1])
    tree, table = design(kit, gate, w)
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
    assert trials[0]['bench'] == trials[1]['bench'] and all(r['kit'] == runs[0]['kit'] for r in runs[:4])
    assert all(s == samples[0] for s in samples)
    assert [r['mode'] for r in runs] == ['linear'] + ['search']*4
    assert runs[0]['gate']['op'] == 'none' and runs[1]['gate']['op'] in ('and', 'xor')
    assert runs[0]['weights'] != runs[1]['weights'] and runs[1]['tree'] == runs[2]['tree']
    assert runs[1]['bits'][0] != runs[2]['bits'][0]
    assert tokens(runs[2]) == tokens(runs[3])
    print('Verified 60 signed Fari frames on 20 streams, five program transfers and ten tests.')
    return samples[0]


def explain(run):
    # Describe only the received program and the resulting prediction.
    # The planner never learns which of the demonstrations used a decoy.
    letters = 'ABCD'
    gate, verdict = run['gate'], run['verdict']
    if verdict['pick'] < 0:
        return 'Neither reading pair nor program gives me a consistent location. I’ll defer.'
    pick, claim = letters[verdict['pick']], letters[run['kit']['claim']]
    if sum(verdict['counts'][2]) != 1:
        return f'Several parcels still fit. I’ll choose parcel {pick}, with some doubt.'
    if gate['op'] == 'none':
        intro = 'I received eleven weights and a rule that never flips the reading.'
    else:
        def clause(atom):
            item = 'the loose weight' if atom['slot'] == 4 else 'parcel '+letters[atom['slot']]
            minimum = f' and weighs at least {atom["min"]} grams' if atom['min'] else ''
            return f'{item} is on a pad{minimum}'

        if gate['op'] == 'one':
            intro = 'My program flips the reading when '+clause(gate['a'])+'.'
        else:
            condition = 'both conditions hold' if gate['op'] == 'and' else 'exactly one condition holds'
            intro = (f'My program flips the reading when {condition}. '
                     f'First, {clause(gate["a"])}. Second, {clause(gate["b"])}.')
    conclusion = ('I’ll keep the report.' if pick == claim else f'I’ll change my answer from {claim} to {pick}.')
    return intro+f' Only parcel {pick} fits both readings under this model. '+conclusion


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
    results = json.loads((ROOT/'structure-results.json').read_text())
    twins = json.loads((ROOT/'structure-twins.json').read_text())
    trace = json.loads((PROOF/'trace.json').read_text())
    keys = (*FIELDS, 'mode', 'narration', 'audio_sha256')
    runs = [dict({k: r[k] for k in keys}, checkpoint=tokens(r)['checkpoint'][0][1],
                 **results['replay']['trials'][i]) for i, r in enumerate(trace['runs'])]
    links = [link for run in trace['runs'] for link in run['links'].values()]
    batch = tuple(tokens(trace['runs'][1])['calibration'][0][1])
    return dict(runs=runs, results=results, twins=twins, validation=rank(batch),
                streams=len(links), frames=2*sum(len(link['transfers']) for link in links))


def check_controls(page):
    # The old stress test and the new linear baseline share all cases.
    previous = json.loads((ROOT/'discovery-results.json').read_text())['scores']['nonlinear']
    families = page['results']['families']
    assert all(previous[k] == v for k, v in families['loose']['scores']['linear'].items())
    for g in families.values():
        assert g['recovery']['exact'] <= g['recovery']['functional'] <= 128
        assert sum(g['recovery'][op] for op in ('none', 'one', 'and', 'xor')) == 128
        for name, stats in g['scores'].items():
            assert stats['cases'] == (16384 if name == 'disconnected' else 4096)
            assert stats['checks'] == 2*stats['cases']
            assert stats['strict_correct'] <= stats['correct'] <= stats['strict_correct'] + stats['deferred']
        assert g['scores']['disconnected']['accuracy'] == .25
    twins = page['twins']
    for name in ('identical_program', 'identical_weights'):
        row = twins[name]
        assert 0 < row['shared_component'] <= twins['trios']
        assert row['paired_probes'] == row['shared_component'] * twins['probes_per_pair']
        assert 0 < row['different_answers'] <= row['paired_probes']
        assert 0 <= row['correct_on_differences'] <= 2*row['different_answers']

    # Four counterfactual standards, not additional instrument queries.
    # On this rectangle the transmitted model and private simulator have
    # the same checkerboard response, impossible for one affine threshold.
    r = page['runs'][1]
    a = r['tree']['first']
    for i, b in enumerate((13, 19)):
        for j, d in enumerate((10, 16)):
            mass = [10, b, 10, d, 5]
            assert dot(features(mass, a), r['weights']) > 0
            bit = 1 ^ int(active(r['gate'], mass, a))
            assert bit == int(i == j) == measure(page['results']['replay']['sensor'], mass, a)


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    samples = audit(saved)
    blind = lab.blind_replay('structure')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        peers = a['peers']
        assert peers['atlas']['system'] == 'linux' and peers['atlas']['arch'] == 'amd64'
        local = [p for name, p in peers.items() if name != 'atlas']
        assert all(p['system'] == 'darwin' and p['arch'] == 'arm64' for p in local)
        assert len({p['pid'] for p in local}) == 3
        assert tokens(a) == tokens(b) and all(a[k] == b[k] for k in FIELDS)
        assert a['narration'] == explain(b) and a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    page = replay()
    check_controls(page)
    assert (len(page['runs']), page['streams'], page['frames']) == (5, 20, 60)
    details = page['results']['replay']
    assert details['calibration'] == samples
    assert len(page['validation']) == 242
    assert page['validation'][0]['gate'] == page['runs'][1]['gate'] == details['sensor']['gate']
    for r, x in zip(page['runs'], json.loads(OBSERVATIONS.read_text())['trials']):
        assert details['sensor'] == x['bench']['sensor']
        assert r['checkpoint'] == encode(r['gate'], r['weights'])
        masses = r['kit']['tare'] + [r['kit']['weight']]
        masses[r['key']] += 6
        assert r['channel'] == ('working' if masses == x['bench']['masses'] else 'disconnected')
    assert [r['verdict']['pick'] == r['key'] for r in page['runs']] == [False, True, True, False, False]
    print('Blind replay, independently reconstructed program search, predictions and narration match.')


class Replay(lab.Replay):
    page = ROOT/'structure.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8194)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('[1-5].wav')}
            server.clips['/model.wav'] = PROOF/'model.wav'
            print(f'Discovering a nonlinear model at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not (ROOT/'structure-twins.json').exists()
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
