"""Use five signed streams per trial to design and execute an independent test."""
import argparse
from contextlib import ExitStack
from functools import lru_cache
from http.server import HTTPServer
from itertools import product
import json
import os
from pathlib import Path
import uuid

from device import Device, sha
import investigation as lab
from revision import command

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'invention-evidence'
OBSERVATIONS = ROOT/'invention-observations.json'
WITNESSES = ('one', 'two', 'three')
CHANNELS = ('board', *WITNESSES, 'scale')
ROUTE = (*CHANNELS, 'scale', 'board')
FIELDS = ('kit', 'tree', 'bits', 'verdict')


def trial(args, x):
    # Every participant starts from scratch. Only the remote balance gets
    # the gross masses. It receives neither the empty labels nor a key ID.
    mode, kit = x['mode'], x['kit']
    assert mode in ('adaptive', 'textbook')
    with ExitStack() as stack:
        atlas = stack.enter_context(Device('Atlas', [os.environ['TALK_MIND'], '--invention-'+mode]))
        others, links = {}, {}
        for role in CHANNELS:
            cmd = (command(args, 2, '--invention-scale') if role == 'scale'
                   else [os.environ['TALK_MIND'], '--invention-'+role])
            peer = others[role] = stack.enter_context(Device(role, cmd))
            call, pins = uuid.uuid4().hex, [atlas.public, peer.public]
            for endpoint in (atlas, peer):
                endpoint.command('join', role=role, call=call, peers=pins)
            links[role] = dict(circuit=dict(call=call, pins=pins), transfers=[])
        others['board'].command('load', tare=kit['tare'], weight=kit['weight'])
        for witness in WITNESSES:
            others[witness].command('load', claim=kit['claim'])
        others['scale'].command('load', **x['bench'])

        sent = atlas.command('start')
        for role in ROUTE:
            assert sent and sent['role'] == role
            reply = others[role].command('receive', packet=sent['packet'])
            ack = atlas.command('receive', packet=reply['packet'])
            lab.transfer(links[role], sent, reply, ack)
            sent = ack.get('question')
        assert sent is None
        peers = dict(atlas=atlas.info, **{k: p.info for k, p in others.items()})
        return dict(peers=peers, links=links, mode=mode, **{k: ack[k] for k in FIELDS})


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    runs = []
    for i, x in enumerate(json.loads(raw)['trials'], 1):
        run = trial(args, x)
        print(i, run['mode'], run['bits'], run['verdict'], flush=True)
        runs.append(run)
    return dict(observations_sha256=sha(raw), runs=runs)


def lean(action, masses, bias):
    left = sum(m for side, m in zip(action, masses) if side == 1)
    right = sum(m for side, m in zip(action, masses) if side == -1)
    return int(left + bias > right)


def tally(worlds):
    return [sum(k == j for k, offset in worlds) for j in range(4)]


def merit(groups):
    # Each leaf contributes the size of the largest consistent key group,
    # the number of states with a unique key, then a collision penalty.
    correct = single = mixed = 0
    for group in groups:
        n = tally(group)
        correct += max(n)
        if max(n) == len(group):
            single += len(group)
        mixed += sum(u*v for i, u in enumerate(n) for v in n[:i])
    return correct, single, -mixed


@lru_cache(maxsize=16)
def predict(tare, weight):
    worlds = list(product(range(4), (-2, 0, 2)))
    # Enumerate physical arrangements and predict each observable bit
    # without calling the planner or using any private measurement.
    predictions = {}
    for raw in product((-1, 0, 1), repeat=5):
        action = raw[::-1]
        if sum(action[:4]) or not any(action[:4]):
            continue
        answers = {}
        for key, bias in worlds:
            m = list(tare) + [weight]
            m[key] += 6
            answers[key, bias] = lean(action, m, bias)
        predictions[action] = answers
    assert len(predictions) == 54
    return worlds, predictions


def partition(group, outcomes):
    return [[w for w in group if outcomes[w] == bit] for bit in (0, 1)]


@lru_cache(maxsize=16)
def design(tare, weight, mode):
    worlds, table = predict(tare, weight)
    best = None
    for a, answers in table.items():
        if mode == 'textbook' and a != (1, 1, -1, -1, 0):
            continue
        next_steps, leaves = [], []
        for branch in partition(worlds, answers):
            b = ((1, -1, 1, -1, 0) if mode == 'textbook' else
                 max((b for b in table if b != a), key=lambda b: merit(partition(branch, table[b]))))
            next_steps.append(list(b))
            leaves += partition(branch, table[b])
        score = merit(leaves)
        if best is None or score > best:
            best, tree = score, dict(first=list(a), next=next_steps, score=score[0])
    return tree


def reconstruct(x, run):
    streams = lab.verify_links(run, CHANNELS, 'invention')

    def exchange(role, request, response):
        tx = next(streams[role])
        assert tx['request']['tokens'] == request and tx['response']['tokens'] == response

    kit, bench = x['kit'], x['bench']
    assert run['kit'] == kit and run['mode'] == x['mode']
    tare, weight, claim = tuple(kit['tare']), kit['weight'], kit['claim']
    exchange('board', [501], [502, *tare, weight])
    for witness in WITNESSES:
        exchange(witness, [503], [504, claim+1])
    tree = design(tare, weight, x['mode'])
    assert run['tree'] == tree
    survivors, table = predict(tare, weight)
    counts, bits = [tally(survivors)], []
    assert bench['weight'] == weight
    for slot in (1, 2):
        a = tree['first'] if slot == 1 else tree['next'][bits[0]]
        bit = lean(a, [*bench['masses'], weight], bench['bias']) ^ bench['flip'][slot-1]
        exchange('scale', [505, slot, *(z+2 for z in a)], [506, slot, bit+1])
        bits.append(bit)
        survivors = partition(survivors, table[tuple(a)])[bit]
        counts.append(tally(survivors))
    last = counts[-1]
    pick = -1
    if survivors:
        pick = claim if last[claim] == max(last) else last.index(max(last))
    exchange('board', [507, pick+2], [508, pick+2])
    assert run['bits'] == bits and run['verdict'] == dict(pick=pick, counts=counts)
    assert all(next(stream, None) is None for stream in streams.values())


def tokens(run):
    return {name: [(tx['request']['tokens'], tx['response']['tokens']) for tx in link['transfers']]
            for name, link in run['links'].items()}


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    trials, runs = json.loads(raw)['trials'], data['runs']
    assert len(trials) == len(runs) == 5
    for x, run in zip(trials, runs):
        reconstruct(x, run)
    assert trials[0]['bench'] == trials[1]['bench']
    assert all(r['kit'] == runs[0]['kit'] for r in runs[:4])
    assert runs[1]['tree'] == runs[2]['tree']
    assert runs[1]['bits'][0] != runs[2]['bits'][0]
    assert tokens(runs[1])['scale'][1][0] != tokens(runs[2])['scale'][1][0]
    assert tokens(runs[2]) == tokens(runs[3])
    print('Verified 70 signed Fari frames across 25 streams, five designs and ten measurements.')


def explain(run):
    # Narrate only what can be inferred from public labels and received
    # bits. In particular the genuine and decoy sessions sound identical.
    letters = 'ABCD'
    claim = letters[run['kit']['claim']]
    d = run['verdict']
    choices = [letters[j] for j, n in enumerate(d['counts'][1]) if n]
    if d['pick'] < 0:
        return 'These readings fit none of my predictions. I cannot locate the key.'
    pick = letters[d['pick']]
    n = d['counts'][2]
    if sum(c > 0 for c in n) == 1:
        return (f'All three witnesses said parcel {claim}. My first weighing leaves parcels '
                + ' and '.join(choices) + f'. After my second weighing, only parcel {pick} fits both readings.')
    if n.count(max(n)) > 1:
        return f'The two fixed weighings leave a tie. I’ll keep the reported parcel, {claim}.'
    return f'Several parcels still fit. Parcel {pick} fits the most possible scale offsets, so I’ll choose it with some doubt.'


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
    results = json.loads((ROOT/'invention-results.json').read_text())
    trace = json.loads((PROOF/'trace.json').read_text())
    titles = ['Fixed test', 'New test', 'Honest twin', 'Decoy', 'Ambiguity']
    keys = (*FIELDS, 'mode', 'narration', 'audio_sha256')
    runs = [dict({k: r[k] for k in keys}, title=titles[i], **results['replay']['trials'][i])
            for i, r in enumerate(trace['runs'])]
    links = [link for run in trace['runs'] for link in run['links'].values()]
    return dict(runs=runs, results=results, streams=len(links),
                frames=2*sum(len(link['transfers']) for link in links))


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('invention')
    audit(blind)
    for i, (a, b) in enumerate(zip(saved['runs'], blind['runs']), 1):
        peers = a['peers']
        assert peers['scale']['system'] == 'linux' and peers['scale']['arch'] == 'amd64'
        local = [p for name, p in peers.items() if name != 'scale']
        assert all(p['system'] == 'darwin' and p['arch'] == 'arm64' for p in local)
        assert len({p['pid'] for p in local}) == 5
        assert tokens(a) == tokens(b) and all(a[k] == b[k] for k in FIELDS)
        assert a['narration'] == explain(b)
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    page = replay()
    assert (len(page['runs']), page['streams'], page['frames']) == (5, 25, 70)
    assert [r['verdict']['pick'] == r['key'] for r in page['runs']] == [False, True, True, False, False]
    assert page['runs'][0]['bits'] == page['runs'][1]['bits']
    for name, scenario in page['results']['scenarios'].items():
        for mode, score in scenario['scores'].items():
            assert score['checks'] == 2*scenario['cases']
            assert score['balance_reads'] == (0 if mode == 'repeat' else score['checks'])
            if name in ('disconnected', 'stuck') or mode == 'repeat':
                assert score['information_bits'] == 0 and score['accuracy'] == .25
    print('Blind replay, signed choices, balance use, disconnected controls and narration match.')


class Replay(lab.Replay):
    page = ROOT/'invention.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8192)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Inventing a test at http://127.0.0.1:{server.server_port}/', flush=True)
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
