"""Record and audit the transfer of a model and its monitoring error count."""
import argparse
from contextlib import ExitStack
from http.server import HTTPServer
import json
import os
from pathlib import Path
import uuid

from device import Device, sha
from discovery import ACTIONS, CHANNELS, dot, fit, tokens
import investigation as lab
from recursive import corrected, design, encode, measure
from revision import command
from structure import extract

ROOT = Path(__file__).resolve().parent
PROOF = ROOT/'uncertainty-evidence'
OBSERVATIONS = ROOT/'uncertainty-observations.json'
FIELDS = ('program', 'weights', 'kit', 'tree', 'bits', 'verdict')
REPORT = ('lesson', 'review')


def trial(args, x):
    with ExitStack() as stack:
        peers, links = {}, {}

        def start(name):
            # Only the learner receives an experimental condition. In
            # both arms the same blank planner starts on the second host.
            role = x['mode'] if name == 'learner' else name
            cmd = (command(args, 2, '--uncertainty-atlas') if name == 'atlas'
                   else [os.environ['TALK_MIND'], '--uncertainty-'+role])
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

        assert x['mode'] in ('masked', 'report')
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
        if ack['question']['role'] == 'scale':
            ack = deliver('scale', ack['question'])
        # The planner has now frozen its decision about the model. Only
        # now does any process receive the public kit or hidden load.
        assert ack['question']['role'] == 'board'
        lesson, review = ack['lesson'], ack.get('review')
        peers['board'].command('load', kit=x['kit'])
        peers['scale'].command('load', masses=bench['masses'])
        for role in ('board', 'scale', 'scale', 'board'):
            ack = deliver(role, ack['question'])
        assert not ack.get('question')
        return dict(peers={k: p.info for k, p in peers.items()}, links=links, mode=x['mode'],
                    lesson=lesson, review=review, **{k: ack[k] for k in FIELDS})


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    runs = []
    for i, x in enumerate(json.loads(raw)['trials'], 1):
        run = trial(args, x)
        runs.append(run)
        review = run['review']
        print(i, run['mode'], run['lesson']['misses'],
              [review[k] for k in ('before', 'after', 'accepted')] if review else 'skip',
              run['bits'], run['verdict'], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def standards(t):
    assert len(t) == 11*128+1 and t[0] == 528
    samples = []
    for i in range(1, len(t), 11):
        mass = t[i:i+5]
        action = tuple(v-2 for v in t[i+5:i+10])
        bit = t[i+10]-1
        assert all(8 <= v <= 24 for v in mass[:4]) and 1 <= mass[4] <= 6
        assert action in ACTIONS and bit in (0, 1)
        samples.append(dict(mass=list(mass), action=list(action), bit=bit))
    return samples


def errors(rows, weights):
    assert len(weights) == 11 and all(abs(v) <= 30000 for v in weights)
    return sum((dot(x, weights) > 0) != (y > 0) for x, y in rows)


def packet(lesson):
    model = lesson['model']
    return [526, 1, lesson['misses']+2, *encode(model['program'], model['weights'])]


def warm_fit(rows, start):
    # Fit new observations starting at the received weights. The final
    # average is truncated towards zero for both signs, as in Go.
    w, total = list(start), [0]*11
    for epoch in range(8):
        for x, y in rows:
            if y*dot(x, w) <= 512:
                w = [a+y*b for a, b in zip(w, x)]
            if epoch >= 4:
                total = [a+b for a, b in zip(total, w)]
    return [(1 if a >= 0 else -1)*(abs(a)//(4*len(rows))) for a in total]


def check_lesson(run, samples, sensor, exchange):
    # Independently reconstruct the retained rule's pre-refit monitor
    # count, then the eleven weights from the 256 signed calibration rows.
    lesson, review = run['lesson'], run['review']
    model = lesson['model']
    assert len(model['program']) in (1, 3, 7, 11, 15)
    rows = corrected(samples, model['program'])
    misses = errors(rows[192:], fit(rows[:192]))
    assert model['weights'] == fit(rows)
    assert run['mode'] in ('masked', 'report')
    assert lesson['misses'] == (misses if run['mode'] == 'report' else -1)
    exchange('checkpoint', [525], packet(lesson))
    if lesson['misses'] <= 10:
        assert review is None
        return model
    fresh = standards(exchange('scale', [527]))
    assert all(s['bit'] == measure(sensor, s['mass'], s['action']) for s in fresh)
    assert fresh != samples[:128] and fresh != samples[128:]
    # The recipient must justify adoption on the reserved 32 known loads
    # before seeing the public kit. Evaluate both models on the same rows.
    candidate = review['proposal']
    assert len(candidate['program']) in (1, 3, 7, 11, 15, 19)
    assert candidate['weights'] == warm_fit(corrected(fresh[:96], candidate['program']), model['weights'])
    before = errors(corrected(fresh[96:], model['program']), model['weights'])
    after = errors(corrected(fresh[96:], candidate['program']), candidate['weights'])
    assert (review['before'], review['after']) == (before, after)
    assert review['accepted'] is (before-after >= 4)
    assert review['model'] == (candidate if review['accepted'] else model)
    return review['model']


def reconstruct(x, run):
    peers, links = run['peers'], run['links']
    assert set(peers) == {'learner', 'atlas', 'board', 'scale'} and set(links) == set(CHANNELS)
    assert len({p['author'] for p in peers.values()}) == 4
    streams = {}
    for channel, (a, b) in CHANNELS.items():
        edge = dict(peers={'atlas': peers[a], channel: peers[b]}, links={channel: links[channel]})
        streams[channel] = lab.verify_links(edge, [channel], 'uncertainty')[channel]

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
    final = check_lesson(run, samples, bench['sensor'], exchange)
    program, w = final['program'], final['weights']
    assert (run['program'], run['weights']) == (program, w)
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
    assert samples[0] == samples[1]
    assert [r['mode'] for r in runs] == ['masked'] + ['report']*4
    # In the paired trial one token changes. All model words are fixed.
    a, b = [packet(r['lesson']) for r in runs[:2]]
    assert a[2] == 1 and b[2] > 12 and a[3:] == b[3:]
    # Repeat the repair with a different hidden load. Calibration, the
    # packet, student standards and decision must be identical.
    second, fifth = runs[1], runs[4]
    assert trials[1]['bench']['masses'] != trials[4]['bench']['masses']
    assert second['kit'] == fifth['kit'] and second['tree'] == fifth['tree']
    assert second['lesson'] == fifth['lesson'] and second['review'] == fifth['review']
    assert samples[1] == samples[4]
    assert tokens(second)['scale'][0] == tokens(fifth)['scale'][0]
    reviews = sum(r['review'] is not None for r in runs)
    print(f'Verified {60+2*reviews} signed Fari frames on 20 streams, five lessons, '
          f'{reviews} independent reviews and ten tests.')


def explain(run):
    # Only describe the information that the recipient actually received.
    misses, review = run['lesson']['misses'], run['review']
    if misses < 0:
        intro = 'The teacher sent a model without an error count. I used it without checking new standards. '
    else:
        noun = 'miss' if misses == 1 else 'misses'
        intro = f'The teacher reported {misses} {noun} in 64 checks. '
        if review is None:
            intro += 'That met my limit, so I kept the model. '
        else:
            intro += ('I requested 128 fresh readings and built a candidate from the first 96. '
                      f'On the other 32, the inherited model missed {review["before"]}. '
                      f'My candidate missed {review["after"]}. ')
            intro += ('I adopted the change. ' if review['accepted'] else
                      'I needed four fewer misses, so I kept the original model. ')
    verdict = run['verdict']
    if verdict['pick'] < 0:
        return intro + 'No parcel fit both tests, so I deferred.'
    pick = 'ABCD'[verdict['pick']]
    if sum(verdict['counts'][2]) != 1:
        return intro + f'Several parcels fit both tests. I chose parcel {pick}.'
    return intro + f'Under this model, only parcel {pick} fit both tests.'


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
    results = json.loads((ROOT/'uncertainty-results.json').read_text())
    inputs = json.loads(OBSERVATIONS.read_text())['trials']
    trace = json.loads((PROOF/'trace.json').read_text())
    keys = (*FIELDS, *REPORT, 'mode', 'narration', 'audio_sha256')
    runs = []
    for i, r in enumerate(trace['runs']):
        packets = tokens(r)
        runs.append(dict({k: r[k] for k in keys}, checkpoint=packets['checkpoint'][0][1],
                         calibration=extract(packets['calibration'][0][1]),
                         standards=standards(packets['scale'][0][1]) if r['review'] else [],
                         sensor=inputs[i]['bench']['sensor'], **results['replay']['trials'][i]))
    links = [link for run in trace['runs'] for link in run['links'].values()]
    holdout = json.loads((ROOT/'uncertainty-holdout.json').read_text())
    stress = json.loads((ROOT/'uncertainty-stress.json').read_text())
    return dict(runs=runs, results=results, holdout=holdout, stress=stress, streams=len(links),
                frames=2*sum(len(link['transfers']) for link in links))


def check_controls(results):
    controls = results['stress']['conditions']
    assert controls['clean']['flipped'] == 0
    assert controls['inverted']['flipped'] == 128*256
    for group in controls.values():
        scores = group['scores']
        assert scores['report']['reviews'] == group['review']['warned'] == group['random']['reviews']
        assert all(x['cases'] == 4096 and x['checks'] == 8192 for x in scores.values())
    old = json.loads((ROOT/'recursive-results.json').read_text())
    for study in (results['results'], results['holdout']):
        families = study['families']
        assert set(families) == set(old['families'])
        for group in [*families.values(), study['aggregate']]:
            rows, review = group['scores'], group['review']
            assert rows['masked']['reviews'] == 0
            assert rows['report']['reviews'] == review['warned'] == review['accepted'] + review['rejected']
            assert rows['always']['reviews'] == group['instruments']
            for mode, row in rows.items():
                assert row['cases'] == group['instruments'] * (128 if mode == 'disconnected' else 32)
                assert row['checks'] == 2*row['cases']
                assert row['standards'] == 128*row['reviews']
                assert row['strict_correct'] <= row['correct'] <= row['strict_correct'] + row['deferred']
            assert rows['disconnected']['accuracy'] == .25
        pooled = study['aggregate']['scores']
        assert pooled['report']['standards'] == pooled['matched']['standards']
        for mode, row in pooled.items():
            for key in ('cases', 'correct', 'reviews', 'standards', 'bit_correct'):
                assert row[key] == sum(f['scores'][mode][key] for f in families.values())
    prior_holdout = json.loads((ROOT/'recursive-holdout.json').read_text())
    for study, previous in ((results['results'], old), (results['holdout'], prior_holdout)):
        for name, family in study['families'].items():
            prior = previous['families'][name]
            baseline = prior.get('scores', prior)['adaptive']
            assert family['first_seed'] == prior['first_seed']
            assert family['review']['warned'] == prior['growth']['unresolved']
            for k in ('cases', 'correct', 'strict_correct', 'deferred', 'bit_correct'):
                assert family['scores']['masked'][k] == baseline[k]


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    blind = lab.blind_replay('uncertainty')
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
    check_controls(page)
    reviews = sum(r['review'] is not None for r in page['runs'])
    assert (len(page['runs']), page['streams'], page['frames']) == (5, 20, 60+2*reviews)
    for r, x in zip(page['runs'], json.loads(OBSERVATIONS.read_text())['trials']):
        assert r['checkpoint'] == packet(r['lesson'])
        masses = r['kit']['tare'] + [r['kit']['weight']]
        masses[r['key']] += 6
        assert r['channel'] == 'working' and masses == x['bench']['masses']
    # The masked replay reproduces the earlier failure exactly.
    prior = json.loads((ROOT/'recursive-evidence'/'trace.json').read_text())['runs'][4]
    control = page['runs'][0]
    assert prior['unresolved'] and all(prior[k] == control[k] for k in FIELDS)
    assert control['checkpoint'][3:] == tokens(prior)['checkpoint'][0][1]
    assert [r['review'] and r['review']['accepted'] for r in page['runs']] == [
        None, True, None, False, True]
    assert [r['key'] == r['verdict']['pick'] for r in page['runs']] == [
        False, True, True, True, False]
    print('Blind replay, inherited models, error reports, reviews, measurements and narration match.')


class Replay(lab.Replay):
    page = ROOT/'uncertainty.html'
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
    commands.add_parser('serve').add_argument('--port', type=int, default=8196)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('[1-5].wav')}
            server.clips['/model.wav'] = PROOF/'model.wav'
            print(f'Teaching uncertainty at http://127.0.0.1:{server.server_port}/', flush=True)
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
