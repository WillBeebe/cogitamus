"""Run independent Cogitamus processes with an opaque Fari packet relay."""
import base64
from contextlib import ExitStack
import json
import os
from pathlib import Path
import random
import subprocess
import uuid

from english import English

ROOT = Path(__file__).resolve().parent
VOCABULARY = json.loads((ROOT / 'collective-vocabulary.json').read_text())


class Peer:
    def __init__(self, name, mode='--collective-peer'):
        self.name = name
        if mode=='--collective-peer':
            self.language = English()
            for label in VOCABULARY:
                self.language.intern(label)
        self.process = subprocess.Popen([os.environ['TALK_MIND'], mode],
                                        text=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        hello = self.read()
        self.author = hello['author']
        self.public = hello['public']

    def read(self):
        line = self.process.stdout.readline()
        if not line:
            raise RuntimeError(f'{self.name} ended unexpectedly')
        return json.loads(line)

    def command(self, op, expect_error=False, **fields):
        self.process.stdin.write(json.dumps(dict(op=op, **fields)) + '\n')
        self.process.stdin.flush()
        result = self.read()
        if bool(result.get('error')) != expect_error:
            raise RuntimeError(f'{self.name}: unexpected {op} result: {result}')
        return result

    def close(self):
        if self.process.stdin.closed:
            return
        try:
            self.process.stdin.close()
            self.process.wait(timeout=3)
        except (subprocess.TimeoutExpired, BrokenPipeError):
            self.process.kill()
            self.process.wait()
        finally:
            self.process.stdout.close()

    def __enter__(self):
        return self

    def __exit__(self, *_):
        self.close()

    def local(self, tokens):
        return self.command('local', tokens=tokens)

    def talk(self, text, names):
        tokens = self.language.parse(text)
        result = self.local(tokens)
        if result.get('evidence'):
            steps = []
            for edge in result['evidence']:
                source = edge['source']
                claim = self.language.route([edge['item'], edge['place']])
                steps.append(('I heard you say ' if source['author'] == self.author
                              else names[source['author']] + ' told me ') + claim + '.')
            answer = ' '.join(steps)
        else:
            answer = self.language.render(result)
        return dict(mind=self.name, heard=text, tokens=tokens, answer=result['tokens'],
                    reply=answer, evidence=result.get('evidence', []))


def connect(a, b):
    call = uuid.uuid4().hex
    pins = [a.public, b.public]
    for peer in (a, b):
        result = peer.command('join', call=call, peers=pins)
        assert 'root' in result
    return dict(call=call, pins=pins)


def tamper(packet):
    # Change a token while retaining the signature and canonical JSON encoding.
    envelope = json.loads(base64.b64decode(packet))
    envelope['tokens'][-1] += 1
    return base64.b64encode(json.dumps(envelope, separators=(',', ':')).encode()).decode()


def learn(learner, teacher, controls=False):
    """The relay forwards signed envelope bytes, without inspecting their meaning."""
    request = learner.command('request')
    if controls:
        rejected = teacher.command('receive', packet=tamper(request['packet']), expect_error=True)
        assert 'accepted' not in rejected
    response = teacher.command('receive', packet=request['packet'])
    assert response['accepted'] == request['frame']
    if controls:
        rejected = learner.command('receive', packet=tamper(response['packet']), expect_error=True)
        assert 'accepted' not in rejected and rejected['root'] == request['root']
    received = learner.command('receive', packet=response['packet'])
    assert received['accepted'] == response['frame']
    assert received['root'] == response['root']
    if controls:
        rejected = learner.command('receive', packet=response['packet'], expect_error=True)
        assert 'accepted' not in rejected and rejected['root'] == received['root']
    return dict(request=request['frame'], response=response['frame'],
                request_envelope=request['packet'], response_envelope=response['packet'],
                matching_root=received['root'],
                rejected_modified_and_replayed=controls)


def synthetic_trials():
    """Each world runs in new processes and a fresh signed call."""
    rng = random.Random(109)
    results = []
    worlds = [(item, bag, room) for item in (100, 105) for bag in (101, 106)
              for room in (102, 103, 104, 107, 108)]
    rng.shuffle(worlds)
    for item, bag, room in worlds:
        with Peer('A') as a, Peer('B') as b:
            connect(a, b)
            assert a.author != b.author and a.process.pid != b.process.pid
            a.local([1, item, bag])
            b.local([1, bag, room])
            assert a.local([2, item])['tokens'] == [102, item, bag]
            before = b.local([2, item])['tokens']
            assert before == [104, item]
            other = 105 if item == 100 else 100
            assert b.local([2, other])['tokens'] == [104, other]
            absent = learn(b, a)
            assert absent['response']['tokens'] == [203, other]
            assert b.local([2, other])['tokens'] == [104, other]
            assert b.local([2, item])['tokens'] == before
            transfer = learn(b, a, controls=True)
            # Reverse direction requires another signed request/response.
            learn(a, b)
            assert a.local([2, item])['tokens'] == [102, item, bag, room]
            # Teacher is no longer running when B answers and explains.
            a.close()
            after = b.local([2, item])['tokens']
            explanation = b.local([3])
            assert after == [102, item, bag, room]
            assert explanation['tokens'] == [103, item, bag, room]
            assert explanation['evidence'] == [
                dict(item=item, place=bag, source=dict(author=a.author, frame=transfer['response']['id'])),
                dict(item=bag, place=room, source=dict(author=b.author))]
            # Forget only imported facts. The recipient's own knowledge survives.
            b.command('forget-peer')
            cleared = b.local([2, item])['tokens']
            assert cleared == before
            assert b.local([2, bag])['tokens'] == [102, bag, room]
            results.append(dict(world=[item, bag, room], before=before, after=after, cleared=cleared))
    return dict(worlds=len(results), isolated_complete=0, coordinated_complete=len(results),
                cleared_complete=0, modified_and_replayed_packets_rejected=3*len(results),
                unknown_fact_responses=len(results),
                trials=results)


def demonstration(voice=False):
    """Run the narrative with the same question clip before and after delivery."""
    heard = {}
    turns, exchanges, track = [], [], []
    if voice:
        from dialogue import input_pcm, samples
        from speech import Speech
        import numpy as np
        engine = Speech()

    with ExitStack() as stack:
        a = stack.enter_context(Peer('Mac'))
        b = stack.enter_context(Peer('Phone'))
        names = {a.author:a.name, b.author:b.name}
        circuit = connect(a, b)

        def say(peer, text):
            if voice:
                if text not in heard:
                    heard[text] = engine.say(text, 'am_michael')
                clip = heard[text]
                recognized = engine.listen(input_pcm(clip))
            else:
                recognized = text
            turn = peer.talk(recognized, names)
            turns.append(turn)
            print(f'{peer.name}: {recognized} → {turn["reply"]}', flush=True)
            if voice:
                for part in (clip, engine.say(turn['reply'], 'af_heart' if peer is b else 'am_adam')):
                    rate, data = samples(part)
                    assert rate == 24000
                    track.extend([data, np.zeros(rate//3, dtype='<i2')])
            return turn

        assert say(a, 'My keys are in the blue bag.')['answer'] == [101, 100, 101, 0]
        assert say(b, 'The blue bag is in the car.')['answer'] == [101, 101, 103, 0]
        query = 'Where are my keys?'
        assert say(a, query)['answer'] == [102, 100, 101]
        before = say(b, query)
        assert before['answer'] == [104, 100]
        exchanges.append(learn(b, a, controls=True))
        # Show A can also learn the complementary location from B.
        exchanges.append(learn(a, b))
        a.close()
        assert a.process.poll() is not None
        after = say(b, query)
        assert after['tokens'] == before['tokens'] and after['answer'] == [102, 100, 101, 103]
        why = say(b, 'How do you know?')
        assert [e['source']['author'] for e in why['evidence']] == [a.author, b.author]
        b.command('forget-peer')
        assert say(b, query)['answer'] == before['answer']
        report = dict(input='synthetic speech' if voice else 'typed English', authors=names,
                      circuit=circuit,
                      distinct_processes=True, teacher_exited_before_answer=True,
                      transfers=exchanges, turns=turns)
    if voice:
        import hashlib
        import wave
        out = ROOT / 'collective-demo'
        out.mkdir(exist_ok=True)
        (out/'question.wav').write_bytes(heard[query])
        report['repeated_question_sha256'] = hashlib.sha256(heard[query]).hexdigest()
        with wave.open(str(out/'conversation.wav'), 'wb') as f:
            f.setparams((1, 2, 24000, 0, 'NONE', 'not compressed'))
            f.writeframes(np.concatenate(track).tobytes())
        (out/'trace.json').write_text(json.dumps(report, indent=2)+'\n')
    return report


if __name__ == '__main__':
    import sys
    if sys.argv[1:] == ['check']:
        result = synthetic_trials()
        print(json.dumps(result, indent=2))
    elif sys.argv[1:] == ['demo']:
        demonstration(voice=True)
    else:
        demonstration()
