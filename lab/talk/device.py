"""Two-device Cogitamus. SSH is the private transport for Fari and lab I/O."""
import argparse
import base64
from contextlib import ExitStack
import hashlib
import io
import json
import os
from pathlib import Path
import platform
import shlex
import socket
import subprocess
import sys
import time
import uuid
import wave

from collective import Peer, learn
from dialogue import input_pcm, samples

ROOT = Path(__file__).resolve().parent
MAX_AUDIO = 500_000
MAX_LINE = 4_000_000


def encode(data):
    return base64.b64encode(data).decode('ascii')


def decode(data):
    raw = base64.b64decode(data, validate=True)
    if not 0 < len(raw) <= MAX_AUDIO:
        raise ValueError('Expected one recording of ten seconds or less.')
    return raw


def sha(data):
    return hashlib.sha256(data).hexdigest()


def wave_pcm(pcm):
    with io.BytesIO() as stream:
        with wave.open(stream, 'wb') as wav:
            wav.setparams((1, 2, 16000, 0, 'NONE', 'not compressed'))
            wav.writeframes(pcm)
        return stream.getvalue()


def read_recording(data):
    with wave.open(io.BytesIO(data)) as wav:
        if (wav.getnchannels() != 1 or wav.getsampwidth() != 2 or wav.getframerate() not in (16000, 24000)
                or not 0.1 <= wav.getnframes()/wav.getframerate() <= 10):
            raise ValueError('Expected mono PCM16 speech at 16 or 24 kHz, at most ten seconds.')
    return input_pcm(data)


def send_json(obj):
    print(json.dumps(obj, ensure_ascii=True), flush=True)


def worker(name, language=False, events=False, initiative=False, curiosity=False):
    """Speech and cognition execute on the machine that owns the signing key."""
    from speech import Speech

    if curiosity:
        from event_dialogue import EventPeer
        events = True
        peer_type = lambda label: EventPeer(label, '--curiosity-peer')
    elif initiative:
        from initiative import InitiativePeer
        peer_type = InitiativePeer
        events = True
    elif events:
        from event_dialogue import EventPeer
        peer_type = EventPeer
    elif language:
        from language import LanguagePeer
        peer_type=LanguagePeer
    else:
        peer_type=Peer
    with peer_type(name) as peer:
        speech = Speech()
        names = {peer.author: name}
        current_input = None
        send_json(dict(author=peer.author, public=peer.public, host=socket.gethostname(),
                       system=platform.system(), arch=platform.machine(),
                       mind_pid=peer.process.pid,
                       reader_sha256=None if language or events else sha((ROOT/'pointer.json').read_bytes()),
                       protocol='curiosity' if curiosity else 'initiative' if initiative else
                       'events' if events else ('open-name' if language else 'fixed-name')))
        while line := sys.stdin.readline(MAX_LINE + 1):
            if len(line) > MAX_LINE:
                return
            try:
                message = json.loads(line)
                op = message.pop('op')
                expect_error = message.pop('expect_error', False)
                if op in ('utterance','text') or (events and op == 'resume'):
                    begin = time.monotonic()
                    if op == 'resume':
                        if peer.turn is None or current_input is None:
                            raise ValueError('No question to resume.')
                        text = peer.turn[0]
                    elif op=='utterance':
                        recording = decode(message['wav'])
                        text = speech.listen(read_recording(recording))
                    else:
                        text = message['text']
                        if not (language or events) or not isinstance(text,str) or not 0<len(text.strip())<=180:
                            raise ValueError('Enter one short sentence in the open-name lab.')
                        recording=text.encode('utf-8')
                    recognized = time.monotonic()
                    if not text:
                        raise ValueError('I could not hear a sentence.')
                    if events and op == 'utterance' and message.get('review') and peer.needs_review(text):
                        # Recognition only. Neither peer sees a new report until
                        # the speaker submits the checked text as another turn.
                        send_json(dict(review=True, heard=text, mind=name))
                        continue
                    if op == 'resume':
                        row = peer.resume(names)
                    elif language:
                        row = peer.talk(text,names,speech.pronunciation if op=='utterance' else None)
                    else:
                        row = peer.talk(text,names)
                    reasoned = time.monotonic()
                    if op != 'resume':
                        current_input = (sha(recording), round((recognized-begin)*1000, 2))
                        cognition_ms = 0
                    cognition_ms += (reasoned-recognized)*1000
                    if events and row['requestable'] and message.get('defer_voice'):
                        send_json(dict(row, input_sha256=current_input[0], input=op, host=socket.gethostname()))
                        continue
                    reply = speech.say(row['reply'], 'af_heart' if name == 'Elora' else 'am_adam')
                    result = dict(row, input_sha256=current_input[0], voice=encode(reply), input=op,
                                  voice_sha256=sha(reply), host=socket.gethostname(),
                                  timing_ms=dict(recognition=current_input[1],
                                                 cognition=round(cognition_ms, 2),
                                                 synthesis=round((time.monotonic()-reasoned)*1000, 2)))
                elif initiative and op in ('scan','advance','offline','intentions'):
                    result = peer.inspect(op)
                    for change in result['followups']:
                        reply = speech.say(change['reply'], 'af_heart' if name == 'Elora' else 'am_adam')
                        change.update(voice=encode(reply), voice_sha256=sha(reply))
                elif curiosity and op in ('round', 'status', 'local', 'adaptive', 'next-plans', 'witness'):
                    result = peer.command(op, expect_error=expect_error, **message)
                elif op == 'fixture' or (op == 'speak' and curiosity):
                    text = message['text']
                    if not isinstance(text, str) or not 0 < len(text) <= 150:
                        raise ValueError('Expected one short fixture.')
                    voice = 'am_michael' if op == 'fixture' else ('af_heart' if name == 'Elora' else 'am_adam')
                    result = {'wav': encode(speech.say(text, voice))}
                elif op == 'join':
                    names = message.pop('names')
                    result = peer.command(op, **message)
                elif op in ('request', 'receive', 'forget-peer'):
                    result = peer.command(op, expect_error=expect_error, **message)
                    if events and op == 'forget-peer':
                        peer.options = []
                        peer.missing_role = False
                        peer.turn = None
                else:
                    raise ValueError('Unknown device operation.')
            except (ValueError, RuntimeError, KeyError, TypeError, wave.Error) as error:
                # The private control channel receives an error; no audio is saved.
                result = {'error': str(error)[:300]}
            send_json(result)


class Device:
    def __init__(self, name, command):
        self.name = name
        self.process = subprocess.Popen(command, text=True, stdin=subprocess.PIPE,
                                        stdout=subprocess.PIPE)
        try:
            self.info = self.read()
            self.author = self.info['author']
            self.public = self.info['public']
        except Exception:
            self.close()
            raise

    def read(self):
        line = self.process.stdout.readline(MAX_LINE + 1)
        if not line or len(line) > MAX_LINE:
            raise RuntimeError(f'{self.name} connection ended or returned an oversized response.')
        return json.loads(line)

    def command(self, op, expect_error=False, **fields):
        self.process.stdin.write(json.dumps(dict(op=op, expect_error=expect_error, **fields))+'\n')
        self.process.stdin.flush()
        result = self.read()
        if bool(result.get('error')) != expect_error:
            raise RuntimeError(f'{self.name}: {result.get("error", "unexpected response")}')
        return result

    def inspect(self, operation):
        return self.command(operation)

    def close(self):
        if self.process.stdin.closed:
            return
        try:
            self.process.stdin.close()
            self.process.wait(timeout=10)
        except (BrokenPipeError, subprocess.TimeoutExpired):
            self.process.kill()
            self.process.wait()
        finally:
            self.process.stdout.close()

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.close()


def remote_command(args):
    # The user selects a host and a preinstalled directory. Quote each remote
    # shell argument; there is no listener or public service on that machine.
    ssh = ['ssh', '-T', '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=10',
           '-o', 'StrictHostKeyChecking=yes', '-o', 'ServerAliveInterval=15',
           '-o', 'ServerAliveCountMax=3']
    if args.host_key_alias:
        ssh += ['-o', 'HostKeyAlias='+args.host_key_alias]
    remote = shlex.quote(args.remote_root)
    setup = ('cd '+remote+' && export PATH="$HOME/.local/bin:$HOME/.cargo/bin:$PATH" '
             '&& export COGITAMUS_VOICE_DIR="$PWD/models" '
             '&& exec ./lab/talk/run.sh device-peer Elora'
             + (' --language' if getattr(args,'language',False) else '')
             + (' --curiosity' if getattr(args, 'curiosity', False) else
                ' --initiative' if getattr(args, 'initiative', False) else
                ' --events' if getattr(args, 'events', False) else ''))
    return ssh + ['--', args.target, setup]


class Circuit:
    def __init__(self, args):
        self.stack = ExitStack()
        try:
            local=[sys.executable, '-B', str(ROOT/'device.py'), 'peer', 'Mac']
            if getattr(args,'language',False):
                local.append('--language')
            if getattr(args,'curiosity',False):
                local.append('--curiosity')
            elif getattr(args,'initiative',False):
                local.append('--initiative')
            elif getattr(args,'events',False):
                local.append('--events')
            self.a = self.stack.enter_context(Device('Mac',local))
            self.b = self.stack.enter_context(Device('Elora', remote_command(args)))
            if (self.a.info['host'] == self.b.info['host'] or self.a.author == self.b.author
                    or self.a.info['reader_sha256'] != self.b.info['reader_sha256']
                    or self.a.info.get('protocol') != self.b.info.get('protocol')):
                raise RuntimeError('Expected two distinct hosts and identities with matching protocols and reader weights.')
            self.pins = [self.a.public, self.b.public]
            self.call = uuid.uuid4().hex
            self.names = {self.a.author:self.a.name, self.b.author:self.b.name}
            for device in (self.a, self.b):
                device.command('join', call=self.call, peers=self.pins, names=self.names)
        except Exception:
            self.stack.close()
            raise

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.stack.close()

    def turn(self, target, recording, share=False, review=False):
        return self.exchange(target,'utterance',dict(wav=encode(recording), review=review),share)

    def text_turn(self,target,text,share=False):
        return self.exchange(target,'text',dict(text=text),share)

    def exchange(self,target,operation,payload,share):
        if target not in ('Mac', 'Elora'):
            raise ValueError('Choose Mac or Elora.')
        device, other = (self.a, self.b) if target == 'Mac' else (self.b, self.a)
        if device.info.get('protocol') == 'initiative':
            from event_dialogue import complete_turn
            from initiative import settle
            row = device.command(operation, defer_voice=share, **payload)
            if row.get('review'):
                return row
            if share:
                row = complete_turn(device, other, row, lambda: device.command('resume', defer_voice=True))
            row['input'] = operation
            return settle(row, device, other if share else None)
        if share and device.info.get('protocol') == 'events':
            from event_dialogue import complete_turn
            first = device.command(operation, defer_voice=True, **payload)
            if first.get('review'):
                return first
            row = complete_turn(device, other, first, lambda: device.command('resume', defer_voice=True))
            row['input'] = operation
            return row
        before = device.command(operation,**payload)
        if before.get('review'):
            return before
        answer=before['answer']
        requestable=before.get('requestable',False) if isinstance(answer,dict) else (
            answer[0] in (102,104) and before['tokens'][0]==2)
        if share and requestable:
            transfer = learn(device, other)
            if before.get('confirmed_text'):
                # A spoken "yes" confirmed the prior spelling. Re-run that
                # same semantic question rather than recognizing "yes" again.
                after = device.command('text',text=before['confirmed_text'])
            else:
                after = device.command(operation,**payload)
            after['transfer'] = transfer
            after['before'] = {k:v for k,v in before.items() if k != 'voice'}
            return after
        return before


def report_row(row):
    return {k:v for k,v in row.items() if k != 'voice'}


def demo(args):
    """The same human question enters the recipient before and after transfer."""
    with Circuit(args) as circuit:
        a, b = circuit.a, circuit.b
        turns, transfers, clips = [], [], []

        def fixture(device, text):
            return decode(device.command('fixture', text=text)['wav'])

        def utter(device, recording, save=True):
            row = circuit.turn(device.name, recording)
            turns.append(report_row(row))
            print(f'{row["host"]}: {row["heard"]} → {row["reply"]}', flush=True)
            if save:
                clips.extend([recording, base64.b64decode(row['voice'])])
            return row

        assert utter(a, fixture(a, 'My keys are in the blue bag.'))['answer'] == [101,100,101,0]
        assert utter(b, fixture(b, 'The blue bag is in the car.'))['answer'] == [101,101,103,0]
        if args.human_question:
            source = Path(args.human_question).read_bytes()
            # Convert the local specimen in memory. The original is never committed.
            pcm = subprocess.run(['ffmpeg','-v','error','-i','pipe:0','-f','s16le',
                                  '-ac','1','-ar','16000','pipe:1'], input=source,
                                 stdout=subprocess.PIPE, check=True).stdout
            question = wave_pcm(pcm)
        else:
            source = None
            question = fixture(a, 'Where are my keys?')
        assert utter(a, question, save=source is None)['answer'] == [102,100,101]
        before = utter(b, question, save=source is None)
        assert before['answer'] == [104,100]
        transfers.append(learn(b, a, controls=True))
        transfers.append(learn(a, b))
        # Shut down the teacher's cognitive process and its local speech worker.
        a.close()
        assert a.process.poll() is not None
        after = utter(b, question, save=source is None)
        assert after['answer'] == [102,100,101,103]
        assert after['tokens'] == before['tokens'] and after['input_sha256'] == before['input_sha256']
        explanation = utter(b, fixture(b, 'How do you know?'))
        assert explanation['evidence'] == [
            dict(item=100, place=101, source=dict(author=a.author, frame=transfers[0]['response']['id'])),
            dict(item=101, place=103, source=dict(author=b.author))]
        b.command('forget-peer')
        cleared = utter(b, question, save=source is None)
        assert cleared['answer'] == before['answer']
        assert cleared['input_sha256'] == before['input_sha256']
        report = dict(devices=[a.info,b.info], circuit=dict(call=circuit.call,pins=circuit.pins),
                      transfers=transfers, teacher_stopped=True, turns=turns,
                      question_sha256=sha(question), question_source_sha256=sha(source) if source else None,
                      question_input='recorded human' if source else 'synthetic')
        args.output.mkdir(parents=True, exist_ok=False)
        (args.output/'trace.json').write_text(json.dumps(report, indent=2)+'\n')
        # Keep the real human source out of the published audio. Only the reply
        # generated on the receiving physical machine is saved for this test.
        (args.output/'receiver-reply.wav').write_bytes(base64.b64decode(after['voice']))
        if source is None:
            import numpy as np
            track = []
            for clip in clips:
                rate, data = samples(clip)
                assert rate == 24000
                track.extend([data,np.zeros(rate//3,dtype='<i2')])
            with wave.open(str(args.output/'conversation.wav'),'wb') as wav:
                wav.setparams((1,2,24000,0,'NONE','not compressed'))
                wav.writeframes(np.concatenate(track).tobytes())
        print(f'Cross-device proof saved to {args.output}', flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest='mode', required=True)
    peer = modes.add_parser('peer')
    peer.add_argument('name', choices=['Mac','Elora'])
    modes_peer = peer.add_mutually_exclusive_group()
    modes_peer.add_argument('--language', action='store_true')
    modes_peer.add_argument('--events', action='store_true')
    modes_peer.add_argument('--initiative', action='store_true')
    modes_peer.add_argument('--curiosity', action='store_true')
    for mode in ('demo','serve'):
        command = modes.add_parser(mode)
        command.add_argument('--target', required=True, help='SSH user and host')
        command.add_argument('--host-key-alias')
        command.add_argument('--remote-root', required=True, help='Absolute installed path on the remote host')
        if mode == 'demo':
            command.add_argument('--output', required=True, type=Path)
            command.add_argument('--human-question', type=Path)
        else:
            command.add_argument('--port', type=int, default=8175)
            console_mode = command.add_mutually_exclusive_group()
            console_mode.add_argument('--language', action='store_true')
            console_mode.add_argument('--events', action='store_true')
            console_mode.add_argument('--initiative', action='store_true')
    args = parser.parse_args()
    if args.mode == 'peer':
        worker(args.name,args.language,args.events,args.initiative,args.curiosity)
    elif args.mode == 'demo':
        demo(args)
    else:
        from device_server import serve
        args.events = args.events or args.initiative
        serve(args)


if __name__ == '__main__':
    main()
