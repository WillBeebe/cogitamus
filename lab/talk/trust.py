"""Signed provenance lab. Only the simulator has labels and potential replies."""
import argparse
from contextlib import ExitStack
from http.server import HTTPServer
import json
import os
from pathlib import Path
import shlex
import subprocess
import uuid

from curious import join_voice
from device import Device, sha
from server import Handler

ROOT = Path(__file__).resolve().parent
PROOF = ROOT / 'trust-evidence'
VOCAB = json.loads((ROOT / 'trust-vocabulary.json').read_text())
TRAIN, TEST = 80, 80


def fixtures():
    return json.loads(subprocess.check_output(
        ['go', 'run', '-mod=readonly', '../trust/fixtures'], cwd=ROOT))


def scenario(n, world):
    # Neither the hidden answer nor the replies to unasked questions are
    # included in this control message. Speaker order is preassigned.
    return dict(number=n, topic=world['topic'], origins=world['origins'],
                initial=[c['speaker'] for c in world['initial']])


def learner_command(args):
    if args.mode != 'demo':
        return [os.environ['TALK_MIND'], '--trust-learner']
    ssh = ['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'StrictHostKeyChecking=yes',
           '-o', 'ConnectTimeout=10', '-o', 'ServerAliveInterval=15']
    if args.host_key_alias:
        ssh += ['-o', 'HostKeyAlias=' + args.host_key_alias]
    return ssh + ['--', args.target, 'exec ' + shlex.quote(args.remote_mind) + ' --trust-learner']


def run(args):
    worlds = fixtures()
    assert len(worlds) == TRAIN + TEST
    with ExitStack() as stack:
        learner = stack.enter_context(Device('Elora', learner_command(args)))
        speakers = [stack.enter_context(Device(name, [os.environ['TALK_MIND'], '--trust-witness']))
                    for name in VOCAB['sources']]
        assert len({p.author for p in [learner, *speakers]}) == 1 + len(speakers)
        if args.mode == 'demo':
            assert learner.info['arch'] != speakers[0].info['arch']
        trace = dict(learner=learner.info, witnesses=[], cases=[])
        for i, speaker in enumerate(speakers):
            call = uuid.uuid4().hex
            for mind in (speaker, learner):
                mind.command('join', index=i, call=call, peers=[learner.public, speaker.public])
            trace['witnesses'].append(dict(speaker.info, call=call))
        for n, world in enumerate(worlds, 1):
            scene = scenario(n, world)
            state = learner.command('case', session=scene)
            if n in (1, TRAIN+1):
                learner.command('verify', value=0, expect_error=True)
                learner.command('case', session=scene, expect_error=True)
            wire = []
            while 'ask' in state:
                i = state['ask']
                assert len(wire) < 3
                fact = world['reports'][i]
                request = state['packet']
                response = speakers[i].command('answer', packet=request,
                                               value=fact['value'], index=fact['origin'])
                state = learner.command('receive', packet=response['packet'])
                assert state['root'] == response['root']
                wire.append(dict(q=request, a=response['packet'], root=state['root']))
            d = state['decision']
            assert d['reports'][:2] == world['initial']
            assert all(r == world['reports'][r['speaker']] for r in d['reports'])
            trace['cases'].append(dict(scene=scene, decision=d, truth=world['truth'], wire=wire))
            if n <= TRAIN:
                # Sole supervision, after both reports. No verify command
                # containing a ground truth is sent for any test case.
                learner.command('verify', value=world['truth'])
            if n in (1, TRAIN, TRAIN+1, TRAIN+TEST):
                learner.command('verify', value=0, expect_error=True)
                learner.command('request', expect_error=True)
            if n % 40 == 0:
                print(f'Completed {n} cases', flush=True)
    return trace


def turns(trace):
    actors = VOCAB['actors']
    for n, case in enumerate(trace['cases'][TRAIN:], 1):
        s = case['scene']
        yield dict(case['decision'], turn=n, topic=s['topic'], truth=case['truth'], origins=s['origins'],
                   actor=actors[(s['number']-1) % len(actors)], names=VOCAB['names'][s['topic']],
                   audio='audio_sha256' in case)


def summarize(trace):
    rows = list(turns(trace))
    for phase in ('before', 'after'):
        print(phase, sum(r[phase]['pick'] == r['truth'] for r in rows), '/', len(rows))
    print('Conflicts', sum(r['conflict'] for r in rows), 'shared origins', sum(r['echo'] for r in rows))
    print('Signed frames', 2 * sum(len(c['wire']) for c in trace['cases']))
    for r in rows:
        if r['before']['pick'] != r['after']['pick'] or r['audio']:
            print(r['turn'], 'echo' if r['echo'] else 'conflict' if r['conflict'] else 'agreement',
                  'right' if r['after']['pick'] == r['truth'] else 'wrong',
                  round(r['after']['confidence'], 3))


def audit(trace):
    subprocess.run([os.environ['TALK_MIND'], '--trust-audit'],
                   input=json.dumps(trace), text=True, check=True)


def utterances(row):
    sources, names = VOCAB['sources'], row['names']
    role = VOCAB['topics'][row['topic']]
    yield f"Who is {row['actor']}'s {role}?", 'af_heart'
    for i, claim in enumerate(row['reports']):
        who, origin = sources[claim['speaker']], sources[claim['origin']]
        if i == 2:
            why = 'Those answers disagree.' if row['conflict'] else 'Both answers came from one source.'
            yield f'{why} {who}, who do you think it is?', 'af_heart'
        attribution = f'according to {origin}, ' if who != origin else ''
        yield f"{who} here. {attribution}It's {names[claim['value']]}.", 'am_adam'
    yield f"My best guess is {names[row['after']['pick']]}.", 'af_heart'


def record(trace, folder):
    # These clips illustrate recorded decisions. No speech is used for scoring.
    from speech import Speech
    folder.mkdir(parents=True, exist_ok=False)
    def save():
        (folder/'trace.json').write_text(json.dumps(trace, separators=(',', ':'))+'\n')
    save()
    rows = list(turns(trace))
    right = lambda r: r['after']['pick'] == r['truth']
    changed = lambda r: r['before']['pick'] != r['after']['pick']
    chosen = {max((r for r in rows if not right(r)), key=lambda r: r['after']['confidence'])['turn']}
    for condition in (
            lambda r: r['conflict'] and changed(r) and right(r),
            lambda r: r['echo'] and changed(r) and right(r),
            lambda r: changed(r) and not right(r) and r['before']['pick'] == r['truth'],
            lambda r: r['next'] < 0 and right(r)):
        example = next((r for r in rows if condition(r)), None)
        if example:
            chosen.add(example['turn'])
    voice = Speech()
    for n in sorted(chosen):
        wav = join_voice(*(voice.say(text, speaker) for text, speaker in utterances(rows[n-1])))
        (folder/f'{n}.wav').write_bytes(wav)
        trace['cases'][TRAIN+n-1]['audio_sha256'] = sha(wav)
        save()


def check():
    data = json.loads((PROOF/'trace.json').read_text())
    audit(data)
    assert all(w['arch'] != data['learner']['arch'] for w in data['witnesses'])
    local = run(argparse.Namespace(mode='text'))
    assert len(data['cases']) == len(local['cases']) == TRAIN+TEST
    for n, (recorded, replayed) in enumerate(zip(data['cases'], local['cases']), 1):
        for key in ('scene', 'truth', 'decision'):
            assert recorded[key] == replayed[key], (n, key)
        if 'audio_sha256' in recorded:
            assert sha((PROOF/f'{n-TRAIN}.wav').read_bytes()) == recorded['audio_sha256']
    print('Reproduced all calibration and held-out decisions against the fixtures.')


class Replay(Handler):
    def do_GET(self):
        if not self.allowed():
            return self.respond({}, 403)
        if self.path == '/':
            return self.respond((ROOT/'trust.html').read_bytes())
        if self.path == '/replay':
            trace = json.loads((PROOF/'trace.json').read_text())
            return self.respond(dict(turns=list(turns(trace)), sources=VOCAB['sources'],
                                     topics=VOCAB['topics'], training=TRAIN,
                                     results=json.loads((ROOT/'trust-results.json').read_text())))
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
    demo = commands.add_parser('demo')
    demo.add_argument('--target', required=True)
    demo.add_argument('--host-key-alias')
    demo.add_argument('--remote-mind', required=True)
    demo.add_argument('--output', type=Path, required=True)
    serve = commands.add_parser('serve')
    serve.add_argument('--port', type=int, default=8183)
    args = parser.parse_args()
    if args.mode == 'check':
        check()
    elif args.mode == 'serve':
        with HTTPServer(('127.0.0.1', args.port), Replay) as server:
            server.clips = {'/audio/' + f.name: f for f in PROOF.glob('*.wav')}
            print(f'Epistemic trust at http://127.0.0.1:{server.server_port}/', flush=True)
            server.serve_forever()
    else:
        result = run(args)
        audit(result)
        summarize(result)
        if args.mode == 'demo':
            record(result, args.output)
