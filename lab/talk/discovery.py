"""Train one Fari learner, hand its weights to a new planner and test a hidden load."""
import argparse
from contextlib import ExitStack
from http.server import HTTPServer
from itertools import product
import json
import os
import subprocess
from pathlib import Path
import uuid

from device import Device, sha
import investigation as lab
from revision import command

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'discovery-evidence'
OBSERVATIONS = ROOT/'discovery-observations.json'
CHANNELS = {'calibration': ('learner', 'scale'), 'checkpoint': ('atlas', 'learner'),
            'board': ('atlas', 'board'), 'scale': ('atlas', 'scale')}
FIELDS = ('weights', 'kit', 'tree', 'bits', 'verdict')


def trial(args, x):
    with ExitStack() as stack:
        peers, links = {}, {}

        def start(name):
            cmd = (command(args, 2, '--discovery-scale') if name == 'scale'
                   else [os.environ['TALK_MIND'], '--discovery-'+name])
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

        # Calibration is closed before the scale receives the test masses.
        bench = x['bench']
        start('learner')
        start('scale')
        join('calibration')
        peers['scale'].command('load', n=x['n'], seed=bench['seed'], sensor=bench['sensor'])
        trained = deliver('calibration', peers['learner'].command('start'))
        assert not trained.get('question')

        # Nothing from the training session is loaded into the planner.
        start('atlas')
        start('board')
        for role in ('checkpoint', 'board', 'scale'):
            join(role)
        ack = deliver('checkpoint', peers['atlas'].command('start'))
        peers['board'].command('load', kit=x['kit'])
        peers['scale'].command('load', masses=bench['masses'])
        for role in ('board', 'scale', 'scale', 'board'):
            ack = deliver(role, ack['question'])
        assert not ack.get('question')
        return dict(peers={k: p.info for k, p in peers.items()}, links=links, n=x['n'],
                    **{k: ack[k] for k in FIELDS})


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    runs = []
    for i, x in enumerate(json.loads(raw)['trials'], 1):
        run = trial(args, x)
        print(i, run['n'], run['bits'], run['verdict'], flush=True)
        runs.append(run)
    return dict(observations_sha256=sha(raw), runs=runs)


def read(sensor, mass, action):
    value = sensor['offset']
    for i, side in enumerate(action):
        if side:
            value += mass[i] * sensor['left' if side == 1 else 'right'][i]
    return int(value > 0)


def features(mass, action):
    v = []
    for m, side in zip(mass, action):
        v += [m if side == 1 else 0, m if side == -1 else 0]
    return v + [10]


def dot(x, weights):
    return sum(v*w for v, w in zip(x, weights))


def fit(rows):
    # Recreate the learner from signed calibration rows alone. The final
    # average is truncated towards zero for both signs, as in Go.
    w, total = [0]*11, [0]*11
    for epoch in range(8):
        for x, y in rows:
            if y*dot(x, w) <= 512:
                w = [a+y*b for a, b in zip(w, x)]
            if epoch >= 4:
                total = [a+b for a, b in zip(total, w)]
    return [(1 if a >= 0 else -1)*(abs(a)//(4*len(rows))) for a in total]


ACTIONS = [tuple(reversed(a)) for a in product((-1, 0, 1), repeat=5)
           if not sum(a[1:]) and any(a[1:])]


def reconstruct_model(t, n, sensor):
    assert n in (32, 256) and len(t) == 11*n+1 and t[0] == 512
    rows, examples = [], []
    for i in range(1, len(t), 11):
        mass = t[i:i+5]
        a = tuple(v-2 for v in t[i+5:i+10])
        bit = t[i+10]-1
        assert all(8 <= v <= 24 for v in mass[:4]) and 1 <= mass[4] <= 6
        assert a in ACTIONS and bit == read(sensor, mass, a)
        rows.append((features(mass, a), 2*bit-1))
        examples.append(dict(mass=mass, action=list(a), bit=bit))
    return fit(rows), examples


def design(kit, w):
    # Independent enumeration over physical placements and possible keys.
    loads = []
    for key in range(4):
        load = kit['tare'] + [kit['weight']]
        load[key] += 6
        loads.append(load)
    table = {a: [dot(features(m, a), w) for m in loads] for a in ACTIONS}
    best = None
    for first, scores in table.items():
        leaves = margin = 0
        branches = []
        for branch in (0, 1):
            keys = [k for k, v in enumerate(scores) if int(v > 0) == branch]

            def merit(a):
                counts = len({table[a][k] > 0 for k in keys})
                distance = sum(min(abs(scores[k]), abs(table[a][k])) for k in keys)
                return counts, distance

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
        streams[channel] = lab.verify_links(edge, [channel], 'discovery')[channel]

    def exchange(role, request, response=None):
        tx = next(streams[role])
        assert tx['request']['tokens'] == request
        received = tx['response']['tokens']
        if response is not None:
            assert received == response
        return received

    bench, kit = x['bench'], x['kit']
    assert run['n'] == x['n'] and run['kit'] == kit and kit['weight'] == bench['masses'][4]
    w, examples = reconstruct_model(exchange('calibration', [511]), x['n'], bench['sensor'])
    assert run['weights'] == w and all(abs(v) <= 30000 for v in w)
    exchange('checkpoint', [513], [514, *(v+30001 for v in w)])
    exchange('board', [515], [516, *kit['tare'], kit['weight'], kit['claim']+1])
    tree, table = design(kit, w)
    assert run['tree'] == tree
    counts, bits = [[1]*4], []
    for slot in (1, 2):
        a = tree['first'] if slot == 1 else tree['next'][bits[0]]
        bit = read(bench['sensor'], bench['masses'], a)
        exchange('scale', [505, slot, *(z+2 for z in a)], [506, slot, bit+1])
        bits.append(bit)
        counts.append([n*int((score > 0) == bit) for n, score in zip(counts[-1], table[tuple(a)])])
    last, claim = counts[-1], kit['claim']
    pick = claim if last[claim] else last.index(1) if any(last) else -1
    exchange('board', [507, pick+2], [508, pick+2])
    assert run['bits'] == bits and run['verdict'] == dict(pick=pick, counts=counts)
    assert all(next(stream, None) is None for stream in streams.values())
    return examples


def tokens(run):
    return {name: [(tx['request']['tokens'], tx['response']['tokens']) for tx in link['transfers']]
            for name, link in run['links'].items()}


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    trials, runs = json.loads(raw)['trials'], data['runs']
    assert len(trials) == len(runs) == 5
    assert len({p['author'] for r in runs for p in r['peers'].values()}) == 20
    samples = [reconstruct(x, r) for x, r in zip(trials, runs)]
    assert trials[0]['bench'] == trials[1]['bench'] and all(r['kit'] == runs[0]['kit'] for r in runs[:4])
    assert samples[0] == samples[1][:32] and all(s == samples[1] for s in samples[2:])
    assert runs[0]['weights'] != runs[1]['weights'] and runs[1]['tree'] == runs[2]['tree']
    assert runs[1]['bits'][0] != runs[2]['bits'][0]
    assert tokens(runs[2]) == tokens(runs[3])
    print('Verified 60 signed Fari frames on 20 streams, five weight transfers and ten tests.')
    return samples[1]


def explain(run):
    # No access to the answer key or sensor here. A decoy and a genuine
    # measurement with the same Fari transcript produce the same account.
    letters = 'ABCD'
    d = run['verdict']
    first = ' and '.join(letters[j] for j, n in enumerate(d['counts'][1]) if n)
    if d['pick'] < 0:
        return 'Neither the readings nor my model can locate the key. No parcel fits both tests.'
    pick, claim = letters[d['pick']], letters[run['kit']['claim']]
    if sum(d['counts'][2]) != 1:
        return f'Several parcels fit both readings. I’ll choose parcel {pick}, with some doubt.'
    source = {32: 'thirty two', 256: 'two hundred and fifty six'}[run['n']]
    conclusion = ('I’ll keep the report.' if pick == claim else f'I’ll revise the report from {claim} to {pick}.')
    return (f'My eleven weights came from {source} calibration readings. '
            f'My first test leaves parcels {first}. Under this model, only parcel {pick} fits both tests. '
            + conclusion)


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
    results = json.loads((ROOT/'discovery-results.json').read_text())
    trace = json.loads((PROOF/'trace.json').read_text())
    keys = (*FIELDS, 'narration', 'audio_sha256')
    runs = [dict({k: r[k] for k in keys}, **results['replay']['trials'][i])
            for i, r in enumerate(trace['runs'])]
    links = [link for run in trace['runs'] for link in run['links'].values()]
    lineage = json.loads((ROOT/'discovery-lineage.json').read_text())
    return dict(runs=runs, results=results, lineage=lineage, streams=len(links),
                frames=2*sum(len(link['transfers']) for link in links))


def check_lineage(data):
    inherited, reset, pooled = data['inherited'], data['reset'], data['pooled']
    assert len(inherited) == len(reset) == 8 and data['new_rows_per_stage'] == 32
    assert inherited[0] == reset[0]
    assert data['instruments'] == 128
    assert data['keys_per_stage'] == 2048 and data['bits_per_stage'] == 32768
    for row in [*inherited, *reset, pooled]:
        assert set(row) == {'keys_correct', 'bits_correct', 'abstained'}
        assert all(type(n) is int and n >= 0 for n in row.values())
        assert row['keys_correct'] + row['abstained'] <= data['keys_per_stage']
        assert row['bits_correct'] <= data['bits_per_stage']
    revision = data['revision']
    for name in ['matched', 'same_polarity', 'opposite_polarity']:
        row = revision[name]
        assert sum(row['decisions'].values()) == revision['instruments']
        for action in ['keep', 'update', 'reset']:
            delta = row['selected_minus_'+action]
            diff = row['selected']['keys_correct'] - row[action]['keys_correct']
            assert delta['mean'] == diff / revision['keys_per_condition']
    for label, other in [('first', inherited[0]), ('reset', reset[-1]), ('pooled', pooled)]:
        delta = data['last_minus_'+label]
        assert sum(delta[k] for k in ('better', 'tied', 'worse')) == data['instruments']
        diff = inherited[-1]['keys_correct'] - other['keys_correct']
        assert delta['mean'] == diff / data['keys_per_stage']
        assert delta['lower_95'] <= delta['mean'] <= delta['upper_95']


def check_checkpoint(run):
    # Bind the standalone WAV to the audited reply, then give a fresh
    # executable only that WAV and the public kit. No calibration rows.
    cmd = ['go', 'run', '-mod=readonly', '../discovery/weights']
    wav = PROOF/'weights.wav'
    exported = subprocess.check_output(cmd+['-export', '2'], cwd=ROOT,
                                       input=(PROOF/'trace.json').read_bytes())
    assert exported == wav.read_bytes()
    loaded = subprocess.check_output(cmd+['-load', str(wav)], cwd=ROOT,
                                     input=json.dumps(run['kit']).encode())
    decoded = json.loads(loaded)
    assert decoded['tree'] == run['tree'] and decoded['weights'] == run['weights']


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    samples = audit(saved)
    check_checkpoint(saved["runs"][1])
    blind = lab.blind_replay('discovery')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        peers = a['peers']
        assert peers['scale']['system'] == 'linux' and peers['scale']['arch'] == 'amd64'
        local = [p for name, p in peers.items() if name != 'scale']
        assert all(p['system'] == 'darwin' and p['arch'] == 'arm64' for p in local)
        assert len({p['pid'] for p in local}) == 3
        assert tokens(a) == tokens(b) and all(a[k] == b[k] for k in FIELDS)
        assert a['narration'] == explain(b) and a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    page = replay()
    assert (len(page['runs']), page['streams'], page['frames']) == (5, 20, 60)
    check_lineage(page['lineage'])
    details = page['results']['replay']
    assert details['calibration'] == samples
    for r, x in zip(page['runs'], json.loads(OBSERVATIONS.read_text())['trials']):
        assert r['n'] == x['n'] and details['sensor'] == x['bench']['sensor']
        masses = r['kit']['tare'] + [r['kit']['weight']]
        masses[r['key']] += 6
        assert r['channel'] == ('working' if masses == x['bench']['masses'] else 'disconnected')
    assert [r['verdict']['pick'] == r['key'] for r in page['runs']] == [False, True, True, False, False]
    print('Blind replay, model updates, frozen predictions, control outcomes and narration match.')


class Replay(lab.Replay):
    page = ROOT/'discovery.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8193)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('[1-5].wav')}
            server.clips['/weights.wav'] = PROOF/'weights.wav'
            print(f'Discovering an instrument at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not (ROOT/'discovery-lineage.json').exists()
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
