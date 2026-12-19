"""Run an investigation without loading the scorecard. Score completed traces separately."""
import argparse
from contextlib import ExitStack
from http.server import HTTPServer
import json
import math
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import uuid

from device import Device, sha
from server import Handler
from revision import WORLD, command, record_tokens, patch_tokens

ROOT = Path(__file__).resolve().parent
PROOF = ROOT / 'investigation-evidence'
MODEL = json.loads((ROOT/'investigation-model.json').read_text())
OBSERVATIONS = ROOT/'investigation-observations.json'
FACTS = {f['id']: f['text'] for f in WORLD['facts']}
NAMES = ['Reports', 'Atlas', 'Elora', 'Piper', 'Instrument']
PAIRS = [(0, 1), (1, 2), (2, 3), (1, 4)]


def connect(peers, calibration):
    links = []
    verification = len(peers) == 6
    for a, b in PAIRS:
        if b == 4 and verification:
            # Pin the reference separately, before requesting station views.
            name = uuid.uuid4().hex
            keys = [peers[a].public, peers[5].public]
            peers[a].command('reference', call=name, peers=keys)
            peers[5].command('join', call=name, peers=keys)
            ref = dict(circuit=dict(call=name, pins=keys), transfers=[])
        call = uuid.uuid4().hex
        pins = [peers[a].public, peers[b].public]
        start = peers[a].command('connect' if b == 4 else 'join', index=b, call=call, peers=pins)
        peers[b].command('join', index=a, call=call, peers=pins)
        link = dict(circuit=dict(call=call, pins=pins), transfers=[])
        links.append(link)
        if b == 4 and calibration is not None:
            # Only route requests that Atlas has already signed. Receipts
            # and paid checks travel over the separate reference stream.
            response = start
            while 'question' in response:
                sent = response['question']
                check = verification and sent['frame']['tokens'][0] in (483, 485, 489)
                log = peers[5 if check else b].command('receive', packet=sent['packet'])
                response = peers[a].command('calibrate', packet=log['packet'])
                transfer(ref if check else link, sent, log, response)
            if verification:
                links.append(ref)
                calibration.update(response['verification'])
            elif 'plan' in response:
                calibration.update(response['plan'])
            else:
                key = 'report' if 'mode' in calibration else 'ratings'
                calibration[key] = response[key]
    return links


def transfer(link, sent, response, ack):
    assert response['accepted'] == sent['frame'] and ack['accepted'] == response['frame']
    assert ack['root'] == response['root']
    link['transfers'].append(dict(request=sent['frame'], response=response['frame'],
        request_envelope=sent['packet'], response_envelope=response['packet'],
        matching_root=ack['root']))


def verify_links(data, channels, experiment):
    """Reopen separate signed streams in order for a star of peers around Atlas."""
    peers, links = data['peers'], data['links']
    assert set(peers) == {'atlas', *channels} and set(links) == set(channels)
    assert len({x['author'] for x in peers.values()}) == len(channels)+1
    for role, link in links.items():
        assert link['circuit']['pins'] == [peers['atlas']['public'], peers[role]['public']]
        subprocess.run([os.environ['TALK_MIND'], '--'+experiment+'-'+role+'-audit'],
                       input=json.dumps(link), text=True, stdout=subprocess.PIPE, check=True)
        for tx in link['transfers']:
            q, a = tx['request'], tx['response']
            assert q['sender'] == peers['atlas']['author'] and q['kind'] == 'say'
            assert a['sender'] == peers[role]['author'] and a['kind'] == 'refer'
            assert a['reply_to'] == q['id']
    return {role: iter(link['transfers']) for role, link in links.items()}


def trial(args, readings, panels=None, *, policy=None, model=MODEL, intervention=None, verification=None):
    with ExitStack() as stack:
        programs = [command(args, i) for i in range(5)]
        programs[1] = [os.environ['TALK_MIND'], '--investigator']
        programs[4] = [os.environ['TALK_MIND'], '--instrument']
        calibration = None
        if verification is not None:
            assert all(x is None for x in (readings, panels, policy, intervention))
            schedule = verification.get('schedule')
            assert schedule in (None, 'greedy', 'humble', 'fill')
            role = '--humility-'+schedule if schedule else '--verify'
            programs[1][-1] = role
            programs[4][-1] = role+'-instrument'
            calibration = {}
        elif intervention is not None:
            assert policy in ('experiment', 'passive') and readings is None and panels is None
            programs[1][-1] = '--intervention-'+policy
            programs[4][-1] = '--intervention-'+policy+'-instrument'
            calibration = dict(mode=policy)
        elif policy is not None:
            assert policy in ('active', 'single') and panels is not None
            programs[1][-1] = '--shared-'+policy
            programs[4][-1] = '--shared-'+policy+'-instrument'
            calibration = dict(mode=policy)
        elif panels is not None:
            programs[1][-1] = '--calibrating-investigator'
            programs[4][-1] = '--calibration-instrument'
            calibration = dict(rows=len(panels))
        peers = [stack.enter_context(Device(name, cmd)) for name, cmd in zip(NAMES, programs)]
        reports, atlas, elora, piper, instrument = peers
        for i in (0, 2, 3):
            peers[i].command('setup', index=i)
        # Load a complete immutable tape into the instrument BEFORE any
        # reports. The Atlas process sees only its selected signed readings.
        if verification is not None:
            ref_role = '--humility-reference' if schedule else '--verify-reference'
            reference = stack.enter_context(Device('Reference', command(args, 2, ref_role)))
            peers.append(reference)
            instrument.command('load', board=verification['sensor'])
            reference.command('load', reference=verification['reference'])
        elif intervention is None:
            instrument.command('load', readings=readings, panels=panels)
        else:
            instrument.command('load', intervention=intervention)
        links = connect(peers, calibration)

        def forward(index, packet):
            arrival = peers[index+1].command('receive', packet=packet['packet'])
            ack = peers[index].command('ack', packet=arrival['packet'])
            transfer(links[index], packet, arrival, ack)
            return arrival

        def relay(packet):
            i = 1
            while packet:
                arrival = forward(i, packet)
                packet = arrival.get('send')
                i += 1

        def snapshots():
            return [p.command('status')['state'] for p in (atlas, elora, piper)]

        # Relay the two conflicting claims, neither designated correct.
        for status, name in enumerate(('original', 'rival'), 1):
            msg = reports.command('record', tokens=record_tokens(status, model[name]+1))
            state = forward(0, msg['send'])
            if status == 1:
                relay(state['send'])
                before = snapshots()
            else:
                assert 'send' not in state and state['state'] == before[0]
        steps = []
        while 'question' in state:
            sent = state['question']
            reading = instrument.command('receive', packet=sent['packet'])
            state = atlas.command('reading', packet=reading['packet'])
            transfer(links[3], sent, reading, state)
            steps.append(state['step'])
            if 'question' in state:
                assert state['state'] == before[0] and 'send' not in state
        # The inference and the first correction emerge from the same
        # signed reading, with no separate command to tell Atlas to revise.
        relay(state.get('send'))
        after = snapshots()
        return dict(peers=[p.info for p in peers], links=links, steps=steps,
                    before=before, after=after, result=state['result'], **(calibration or {}))


def collect(args):
    raw = OBSERVATIONS.read_bytes()
    runs = []
    for i, readings in enumerate(json.loads(raw), 1):
        run = trial(args, readings)
        runs.append(run)
        print('Run', i, [(MODEL['tests'][s['index']]['label'], s['answer']) for s in run['steps']],
              'decision', run['result']['pick'], flush=True)
    return dict(observations_sha256=sha(raw), runs=runs)


def verify_inference(run, tests, model=MODEL):
    """Independent calculation using integer likelihoods and posterior entropy."""
    def distribution(weights):
        return [x / sum(weights) for x in weights]

    def entropy(weights):
        return -sum(p * math.log2(p) for p in distribution(weights))

    def update(weights, test, answer):
        if answer == -1:
            return weights
        a = test['accuracy']
        return [w * (a if prediction == answer else 100-a)
                for w, prediction in zip(weights, test['yes'])]

    def close(actual, expected):
        assert len(actual) == len(expected)
        assert all(math.isclose(x, y, abs_tol=1e-12, rel_tol=1e-12)
                   for x, y in zip(actual, expected))

    weights = [2, 2, 2]
    weights[model['original']] = weights[model['rival']] = 9
    seen = {}
    pick = -1
    for step in run['steps']:
        assert pick < 0
        close(step['before'], distribution(weights))
        gains = []
        for test in tests:
            expected = 0
            for outcome in (0, 1):
                posterior = update(weights, test, outcome)
                expected += sum(posterior) / (100 * sum(weights)) * entropy(posterior)
            gain = (entropy(weights)-expected) * test['availability'] / 100
            gains.append(0 if test['origin'] in seen else max(0, gain))
        close(step['gains'], gains)
        assert max(gains) > 1e-12
        assert step['index'] == next(i for i,g in enumerate(gains) if g >= max(gains)-1e-12)
        test = tests[step['index']]
        weights = update(weights, test, step['answer'])
        seen[test['origin']] = (test['yes'], step['answer'])
        close(step['after'], distribution(weights))
        leader, rival, _ = sorted(range(3), key=weights.__getitem__, reverse=True)
        backing = min(sum(pred[leader] == answer != pred[h] for pred, answer in seen.values())
                      for h in range(3) if h != leader and weights[h] == weights[rival])
        assert step['support'] == backing
        if 10 * weights[leader] >= 9 * sum(weights) and backing >= 2:
            pick = leader
    result = run['result']
    close(result['prob'], distribution(weights))
    assert (result['best'], result['support'], result['pick']) == (leader, backing, pick)
    assert pick >= 0 or result['spent'] == model['budget'] or all(
        t['origin'] in seen or len(set(t['yes'])) == 1 or t['availability'] == 0 for t in tests)


def audit(data):
    raw = OBSERVATIONS.read_bytes()
    assert data['observations_sha256'] == sha(raw)
    tapes = json.loads(raw)
    assert len(tapes) == 4
    audit_runs(data, tapes)


def audit_runs(data, tapes, verify_log=None, *, model=MODEL, sensor_audit=None, verify_plan=None, verify_checks=None,
               reference_audit='--reference-audit'):
    assert len(data['runs']) == len(tapes) > 0
    mode_sensor = '--investigation-audit' if verify_log is None else '--calibration-audit'
    pairs = PAIRS + ([(1, 5)] if verify_checks else [])
    count = 0
    for index, (run, tape) in enumerate(zip(data['runs'], tapes)):
        if sensor_audit:
            mode_sensor = sensor_audit(index)
        peers, links = run['peers'], run['links']
        assert len(peers) == len({p['author'] for p in peers}) == len(pairs)+1
        assert len(links) == len(pairs)
        for i, (a, b) in enumerate(pairs):
            link = links[i]
            mode = {3: mode_sensor, 4: reference_audit}.get(i, '--revision-audit')
            subprocess.run([os.environ['TALK_MIND'], mode], input=json.dumps(link),
                           text=True, stdout=subprocess.PIPE, check=True)
            assert link['circuit']['pins'] == [peers[a]['public'], peers[b]['public']]
            for tx in link['transfers']:
                request, reply = tx['request'], tx['response']
                assert request['sender'] == peers[a]['author'] and request['kind'] == 'say'
                assert reply['sender'] == peers[b]['author'] and reply['kind'] == 'refer'
                assert reply['reply_to'] == request['id']
                if i < 3:
                    assert reply['tokens'] == [463]
                count += 2
        assert [x['request']['tokens'] for x in links[0]['transfers']] == [
            record_tokens(1, model['original']+1), record_tokens(2, model['rival']+1)]
        evidence = links[3]['transfers']
        tests = model['tests']
        if verify_checks is not None:
            verify_checks(index, run, evidence[:2], links[4]['transfers'])
            evidence = evidence[2:]
        elif verify_plan is not None:
            verify_plan(index, run, evidence[:3])
            evidence = evidence[3:]
        elif verify_log is not None:
            tests = verify_log(index, run, evidence[0])
            evidence = evidence[1:]
        assert 0 < len(evidence) == len(run['steps']) == run['result']['spent'] <= model['budget']
        origins = set()
        for s, tx in zip(run['steps'], evidence):
            j = s['index']
            assert 0 <= j < len(tape)
            origin = model['tests'][j]['origin']
            assert origin not in origins and s['answer'] == tape[j]
            origins.add(origin)
            assert tx['request']['tokens'] == [471, j+1, origin]
            assert tx['response']['tokens'] == [472, j+1, origin, tape[j]+2]
        verify_inference(run, tests, model)
        for i in (1, 2):
            scope = set(WORLD['minds'][i-1]['scope'])
            old = set(run['before'][i-1]['held']) & scope
            new = set(run['after'][i-1]['held']) & scope
            expected = [patch_tokens(dict(to=i+1, version=1, drop=[], add=sorted(old)))]
            if old != new:
                expected.append(patch_tokens(dict(to=i+1, version=2, drop=sorted(old-new), add=sorted(new-old))))
            assert [tx['request']['tokens'] for tx in links[i]['transfers']] == expected
            for key, facts in [('before', old), ('after', new)]:
                imported = run[key][i]['imports'] or []
                assert imported == ([{'from': i, 'facts': sorted(facts)}] if facts else [])
        changed = run['result']['pick'] not in (-1, model['original'])
        assert changed == (run['before'] != run['after'])
        if changed:
            assert len(links[1]['transfers']) == len(links[2]['transfers']) == 2
    print('Verified', count, 'signed frames across', len(pairs)*len(tapes), 'streams.')


def blind_replay(lab='investigation'):
    """Rebuild the device trials with no scorecard or previous run in the lab directory."""
    with tempfile.TemporaryDirectory() as directory:
        for source in ROOT.glob('*.py'):
            if not source.name.endswith('_fixture.py'):
                shutil.copyfile(source, Path(directory)/source.name)
        for name in ('collective-vocabulary', 'trust-vocabulary', 'revision-world',
                     'investigation-model', lab+'-observations'):
            shutil.copyfile(ROOT/(name+'.json'), Path(directory)/(name+'.json'))
        if lab in ('shared', 'intervention', 'verification', 'humility'):
            shutil.copyfile(ROOT/'shared-model.json', Path(directory)/'shared-model.json')
        subprocess.run([sys.executable, '-B', lab+'.py', 'blind'], cwd=directory,
                       check=True, env=dict(os.environ, TALK_MIND=str(Path(os.environ['TALK_MIND']).resolve())))
        return json.loads((Path(directory)/'blind.json').read_text())


def check():
    saved = json.loads((PROOF/'trace.json').read_text())
    audit(saved)
    local = blind_replay()
    audit(local)
    for i, (a, b) in enumerate(zip(saved['runs'], local['runs']), 1):
        assert a['peers'][1]['arch'] == a['peers'][3]['arch'] != a['peers'][2]['arch']
        # Floating point diagnostics were checked numerically in both audits.
        for key in ('before', 'after'):
            assert a[key] == b[key], (i, key)
        assert [(s['index'], s['answer']) for s in a['steps']] == [
            (s['index'], s['answer']) for s in b['steps']]
        assert a['audio_sha256'] == sha((PROOF/f'{i}.wav').read_bytes())
    runs = saved['runs']
    assert [r['result']['pick'] for r in runs] == [0, 1, -1, 2]
    assert runs[0]['steps'][0]['index'] == runs[1]['steps'][0]['index']
    assert runs[0]['steps'][1]['index'] != runs[1]['steps'][1]['index']
    assert all(17 in r['after'][2]['held'] for r in runs)
    assert 16 in runs[0]['after'][2]['held'] and 15 in runs[1]['after'][2]['held']
    assert set(runs[3]['after'][2]['held']).isdisjoint({13,14,15,16})
    print('Replayed all decisions, corrections, retained facts and audio digests.')


def labels(ids):
    return [FACTS[i] for i in ids]


def display_run(i, run):
    deliveries = []
    for j in (1, 2):
        scope = set(WORLD['minds'][j-1]['scope'])
        a = set(run['before'][j-1]['held']) & scope
        b = set(run['after'][j-1]['held']) & scope
        if a != b:
            deliveries.append({'from': NAMES[j], 'to': NAMES[j+1],
                               'drop': labels(sorted(a-b)), 'add': labels(sorted(b-a))})
    piper = {k: labels(run[k][2]['held']) for k in ('before', 'after')}
    return dict(title='Trial '+chr(65+i), steps=run['steps'], result=run['result'],
                deliveries=deliveries, piper=piper, audio='audio_sha256' in run)


def replay():
    data = json.loads((PROOF/'trace.json').read_text())
    runs = [display_run(i, run) for i, run in enumerate(data['runs'])]
    # Only the retrospective view gets the external scorecard. Neither
    # collect(), the signed peers nor the audit reads this file.
    scores = json.loads((ROOT/'investigation-scorecard.json').read_text())
    assert len(scores) == len(runs)
    for row, name in zip(runs, scores):
        row['truth'] = MODEL['names'].index(name)
    return dict(MODEL, prior=runs[0]['steps'][0]['before'], threshold=.9, runs=runs,
                results=json.loads((ROOT/'investigation-results.json').read_text()))


def save(data, folder, introduction=None, model=MODEL):
    from speech import Speech
    folder.mkdir(parents=True, exist_ok=False)
    trace = folder/'trace.json'
    trace.write_text(json.dumps(data, indent=2)+'\n')
    voice = Speech()
    for i, run in enumerate(data['runs'], 1):
        lines = [introduction(run) if introduction else 'I heard Mae, then Ivy.']
        for step in run['steps']:
            question = model['tests'][step['index']]['question']
            lines.append(question+' '+{0:'No.', 1:'Yes.', -1:'No reading.'}[step['answer']])
        choice = run['result']['pick']
        if choice == -1:
            lines.append('I still have doubts. I’ll leave the question open.')
        elif choice == model['original']:
            lines.append('The evidence supports Mae. I’ll keep the plan.')
        else:
            lines.append('I need to correct my earlier message. Elora, the key is for '+model['names'][choice]+'.')
        clip = voice.say(' '.join(lines), 'af_heart')
        (folder/f'{i}.wav').write_bytes(clip)
        run['audio_sha256'] = sha(clip)
        trace.write_text(json.dumps(data, indent=2)+'\n')


class Replay(Handler):
    page = ROOT/'investigation.html'
    payload = staticmethod(replay)

    def do_GET(self):
        if not self.allowed():
            return self.respond({}, 403)
        if self.path == '/':
            return self.respond(self.page.read_bytes())
        if self.path == '/replay':
            return self.respond(self.payload())
        if self.path in self.server.clips:
            raw = self.server.clips[self.path].read_bytes()
            self.send_response(200)
            self.send_header('Content-Type', 'audio/wav')
            self.send_header('Content-Length', str(len(raw)))
            self.end_headers()
            return self.wfile.write(raw)
        return self.respond({}, 404)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='mode', required=True)
    commands.add_parser('check')
    commands.add_parser('text')
    commands.add_parser('blind', help='Run without a scorecard in an isolated copy')
    commands.add_parser('audit').add_argument('trace', type=Path, nargs='?', default=PROOF/'trace.json')
    demo = commands.add_parser('demo')
    demo.add_argument('--target', required=True)
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-mind', required=True)
    demo.add_argument('--output', type=Path, required=True)
    commands.add_parser('serve').add_argument('--port', type=int, default=8185)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Autonomous investigation at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    elif args.mode == 'blind':
        assert not (ROOT/'investigation-scorecard.json').exists() and not PROOF.exists()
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
