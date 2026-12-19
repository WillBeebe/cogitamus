"""Route signed reports. Only the receiving Go minds decide what to revise and send."""
import argparse
from contextlib import ExitStack
from http.server import HTTPServer
import json
import os
from pathlib import Path
import shlex
import subprocess
import uuid

from device import Device, sha
from server import Handler
import trust

ROOT = Path(__file__).resolve().parent
PROOF = ROOT / 'revision-evidence'
WORLD = json.loads((ROOT / 'revision-world.json').read_text())
SOURCE = ROOT / 'trust-evidence' / 'trace.json'


def evidence():
    # Reuse an actual error from the signed trust run. The source record is
    # the only participant that sees the verified outcome in the fixtures.
    raw = SOURCE.read_bytes()
    trace = json.loads(raw)
    trust.audit(trace)
    index = WORLD['case'] - 1
    previous = trace['cases'][index]
    fixture = trust.fixtures()[index]
    prediction = previous['decision']['after']
    assert previous['scene'] == trust.scenario(index+1, fixture)
    assert previous['decision']['reports'] == fixture['initial']
    assert previous['truth'] == fixture['truth'] != prediction['pick']
    assert prediction['confidence'] > 0.97 and previous['scene']['topic']+1 == WORLD['topic']
    return dict(trace_sha256=sha(raw), trust_case=index+1-trust.TRAIN,
                estimate=prediction['pick']+1, confidence=prediction['confidence'],
                outcome=fixture['truth']+1)


def command(args, i, role='--revision-peer'):
    assert role in ('--revision-peer', '--verify-reference', '--humility-reference',
                    '--verifier-primary', '--verifier-third', '--invention-scale', '--discovery-scale',
                    '--structure-atlas', '--recursive-atlas', '--uncertainty-atlas',
                    '--skepticism-learn', '--skepticism-count',
                    '--forgetting-adaptive', '--forgetting-full', '--forgetting-four')
    if args.mode != 'demo' or i != 2:
        return [os.environ['TALK_MIND'], role]
    ssh = ['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
           '-o', 'ConnectTimeout=10', '-o', 'ServerAliveInterval=15']
    if args.host_key_alias:
        ssh += ['-o', 'HostKeyAlias=' + args.host_key_alias]
    return ssh + ['--', args.target, 'exec ' + shlex.quote(args.remote_mind) + ' ' + role]


def record_tokens(status, value):
    return [461, WORLD['case'], WORLD['topic'], status, value]


def patch_tokens(patch):
    drop, add = patch['drop'] or [], patch['add'] or []
    return [462, patch['to'], patch['version'], len(drop), *drop, len(add), *add]


def run(args, source, confirm_prior=False):
    with ExitStack() as stack:
        names = ['Records'] + [x['name'] for x in WORLD['minds']]
        peers = [stack.enter_context(Device(name, command(args, i))) for i, name in enumerate(names)]
        assert len({p.author for p in peers}) == len(peers)
        if args.mode == 'demo':
            assert peers[1].info['arch'] == peers[3].info['arch'] != peers[2].info['arch']
        for i, peer in enumerate(peers):
            peer.command('setup', index=i)
        links = []
        for i, (a, b) in enumerate(zip(peers, peers[1:])):
            call, pins = uuid.uuid4().hex, [a.public, b.public]
            a.command('join', index=i+1, call=call, peers=pins)
            b.command('join', index=i, call=call, peers=pins)
            links.append(dict(circuit=dict(call=call, pins=pins), transfers=[]))
        steps = []
        states = [p.command('status')['state'] for p in peers[1:]]
        # These are the only exogenous events. In particular, the relay
        # has no command to ask either downstream mind to repair its beliefs.
        final = source['estimate'] if confirm_prior else source['outcome']
        for status, value in enumerate((source['estimate'], source['outcome'], final), 1):
            packet = peers[0].command('record', tokens=record_tokens(status, value))['send']
            i = 0
            while packet:
                sender, receiver = peers[i], peers[i+1]
                delayed = i == 2 and status == 3
                if delayed:
                    # Simulate a lost packet. Neither state nor the message
                    # can change while the sender awaits the receipt.
                    assert receiver.command('status')['state'] == states[i]
                    retry = sender.command('retry')['send']
                    assert retry == packet
                    packet = retry
                arrival = receiver.command('receive', packet=packet['packet'])
                assert arrival['accepted'] == packet['frame']
                if delayed:
                    # Simulate a lost receipt as well. Applying this change a
                    # second time would be a protocol error.
                    retry = sender.command('retry')['send']
                    again = receiver.command('receive', packet=retry['packet'])
                    assert again['duplicate'] and again['state'] == arrival['state']
                    assert again['packet'] == arrival['packet'] and 'send' not in again and 'change' not in again
                ack = sender.command('ack', packet=arrival['packet'])
                assert ack['accepted'] == arrival['frame'] and ack['root'] == arrival['root']
                sender.command('retry', expect_error=True)
                links[i]['transfers'].append(dict(request=packet['frame'], response=arrival['frame'],
                    request_envelope=packet['packet'], response_envelope=arrival['packet'],
                    matching_root=ack['root']))
                states[i] = arrival['state']
                change = arrival['change']
                steps.append(dict(mind=i+1, states=states.copy(), change=change, delayed=delayed))
                print('Step', len(steps), receiver.name, 'removed', change['drop'] or [],
                      'added', change['add'] or [], 'preserved', change['preserved'] or [], flush=True)
                packet = arrival.get('send')
                assert bool(packet) == bool(change['out'])
                if packet:
                    assert packet['frame']['tokens'] == patch_tokens(change['out'][0])
                i += 1
        assert [p.command('status')['state'] for p in peers[1:]] == states
        return dict(source=source, peers=[p.info for p in peers], links=links, steps=steps)


def audit(data, source):
    assert data['source'] == source and len(data['links']) == 3
    assert len(data['peers']) == len({p['author'] for p in data['peers']}) == 4
    steps = data['steps']
    assert [s['mind'] for s in steps] == [1, 2, 3, 1, 1, 2, 3]
    assert [s['delayed'] for s in steps] == [False]*6 + [True]
    for i, link in enumerate(data['links']):
        subprocess.run([os.environ['TALK_MIND'], '--revision-audit'],
                       input=json.dumps(link), text=True, check=True)
        a, b = data['peers'][i:i+2]
        assert link['circuit']['pins'] == [a['public'], b['public']]
        if i == 0:
            messages = [record_tokens(j, v) for j, v in enumerate(
                (source['estimate'], source['outcome'], source['outcome']), 1)]
        else:
            messages = [patch_tokens(p) for s in steps if s['mind'] == i for p in s['change']['out'] or []]
        assert len(messages) == len(link['transfers']) == (3 if i == 0 else 2)
        for tokens, transfer in zip(messages, link['transfers']):
            sent, reply = transfer['request'], transfer['response']
            assert sent['tokens'] == tokens and sent['kind'] == 'say' and sent['sender'] == a['author']
            assert reply['sender'] == b['author'] and reply['kind'] == 'refer' and reply['tokens'] == [463]
            assert reply['reply_to'] == sent['id']
    assert steps[2]['states'] == steps[3]['states'] and not steps[3]['change']['out']
    assert steps[4]['states'][1:] == steps[3]['states'][1:]
    assert steps[5]['states'][2] == steps[4]['states'][2]
    assert steps[5]['change']['preserved'] == [10]
    assert [s['held'] for s in steps[-1]['states']] == [
        [2, 3, 5], [5, 6, 7, 9, 10, 11, 12], [9, 10, 14, 16, 17, 18]]
    print('Verified the record, both original disclosures, both proactive corrections and all receipts.')


# Narration is added after auditing the run. It never enters a decision.
CAPTIONS = [
    ('adopt', 'The mistaken belief', 'Atlas uses the trust lab’s prediction to decide who gets the spare key.',
     'I believe Grace’s cousin is Mae. Elora, the spare key is for Mae.'),
    ('teach', 'A locker follows from a name', 'Elora knows which locker Mae uses and sends the delivery instructions to Piper.',
     'Mae uses the red locker. Piper, send the key there, and keep the red locker stop.'),
    ('teach', 'A route follows from a locker', 'Piper plans a route and a label. It has never heard the claim about Grace’s cousin.',
     'I’ll put the key on the red route and print a red label.'),
    ('challenge', 'An unconfirmed contradiction', 'A provisional record names Ivy. Atlas keeps its current belief until the record is confirmed.',
     'This record says Ivy. I’ll wait for confirmation before changing the plan.'),
    ('verify', 'Atlas corrects Elora', 'A confirmed record names Ivy. Atlas retracts the old recipient and sends the new one without waiting for a question.',
     'I was wrong about Grace’s cousin. Elora, please change the recipient from Mae to Ivy.'),
    ('correct', 'Elora corrects Piper', 'The key changes lockers. The parcel still needs a red stop. We delay Elora’s outgoing correction here.',
     'The parcel still needs a red stop. Piper, move the key to the blue locker.'),
    ('correct', 'Piper revises the route', 'The retry arrives. Piper updates the route and label once, even when the receipt is lost and the message arrives twice.',
     'The key is on the blue route now. I’ll print a blue label and keep the red stop.'),
]


def save(data, folder):
    from speech import Speech
    folder.mkdir(parents=True, exist_ok=False)
    speech = Speech()
    for i, (step, caption) in enumerate(zip(data['steps'], CAPTIONS), 1):
        voice = 'af_heart' if step['mind'] == 2 else 'am_michael' if step['mind'] == 3 else 'am_adam'
        clip = speech.say(caption[3], voice)
        (folder/f'{i}.wav').write_bytes(clip)
        step['audio_sha256'] = sha(clip)
    (folder/'trace.json').write_text(json.dumps(data, indent=2)+'\n')


def check(source):
    trace = json.loads((PROOF/'trace.json').read_text())
    audit(trace, source)
    assert trace['peers'][1]['arch'] == trace['peers'][3]['arch'] != trace['peers'][2]['arch']
    local = run(argparse.Namespace(mode='text'), source)
    for i, (step, expected) in enumerate(zip(trace['steps'], local['steps']), 1):
        assert step.pop('audio_sha256') == sha((PROOF/f'{i}.wav').read_bytes())
        assert step == expected
    assert len(local['steps']) == 7
    unchanged = run(argparse.Namespace(mode='text'), source, confirm_prior=True)
    assert len(unchanged['steps']) == 5 and unchanged['steps'][-1]['states'] == unchanged['steps'][2]['states']
    assert not unchanged['steps'][-1]['change']['out']
    print('Rebuilt all snapshots. Confirming the old belief sent no correction.')


class Replay(Handler):
    def do_GET(self):
        if not self.allowed():
            return self.respond({}, 403)
        if self.path == '/':
            return self.respond((ROOT/'revision.html').read_bytes())
        if self.path == '/replay':
            data = json.loads((PROOF/'trace.json').read_text())
            for step, (kind, title, detail, _) in zip(data['steps'], CAPTIONS):
                step.update(kind=kind, title=title, detail=detail, audio='audio_sha256' in step)
            return self.respond(dict(WORLD, steps=data['steps'], source=data['source'],
                                     results=json.loads((ROOT/'revision-results.json').read_text())))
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
    commands.add_parser('audit').add_argument('trace', type=Path, nargs='?', default=PROOF/'trace.json')
    demo = commands.add_parser('demo')
    demo.add_argument('--target', required=True)
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-mind', required=True)
    demo.add_argument('--output', type=Path, required=True)
    commands.add_parser('serve').add_argument('--port', type=int, default=8184)
    args = parser.parse_args()
    if args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/'+f.name: f for f in PROOF.glob('*.wav')}
            print(f'Belief revision at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    else:
        source = evidence()
        if args.mode == 'check':
            check(source)
        elif args.mode == 'audit':
            audit(json.loads(args.trace.read_text()), source)
        else:
            result = run(args, source)
            audit(result, source)
            if args.mode == 'demo':
                save(result, args.output)
