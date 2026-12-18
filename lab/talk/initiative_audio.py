"""Reproduce unsolicited plan updates between two physical speech endpoints."""
import argparse
import base64
import io
import json
from pathlib import Path
import wave

from device import Circuit, decode, sha
from event_dialogue import CODE, encode_event


# Expected symbols are hand labeled independently of the English parser.
# Only the audio, never the labels, enters the recognizer and the mind.
SCRIPT = [
    ('Elora', 'Ben plans to give the book to his brother.',
     ('plan', 2, 'ben', 'book', '', 'brother', '')),
    ('Mac', 'Sam has the camera.',
     ('hold', 2, 'sam', 'camera', '', '', '')),
    ('Mac', "Sam is Ben's brother.",
     ('relation', 2, 'ben', '', 'sam', 'brother', '')),
    ('Mac', 'I think Ben gave the book to Sam.',
     ('give', 1, 'ben', 'book', 'sam', '', '')),
    ('Mac', 'Ben gave the book to Sam.',
     ('give', 2, 'ben', 'book', 'sam', '', '')),
    ('Mac', 'Ben gave the book to Sam.',
     ('give', 2, 'ben', 'book', 'sam', '', '')),
    ('Elora', 'How do you know?',
     ('why', 2, '', '', '', '', '')),
]


def without_audio(data):
    """Keep digests and provenance, including for nested replies and follow-ups."""
    if isinstance(data, dict):
        return {k: without_audio(v) for k, v in data.items() if k != 'voice'}
    if isinstance(data, list):
        return [without_audio(v) for v in data]
    return data


def append_audio(track, sound):
    with wave.open(io.BytesIO(sound)) as clip:
        if (clip.getnchannels(), clip.getsampwidth(), clip.getframerate()) != (1, 2, 24000):
            raise ValueError('Expected mono PCM16 at 24 kHz.')
        data = clip.readframes(clip.getnframes())
        if not any(data):
            raise ValueError('Empty or silent audio clip.')
        track.writeframes(data)
        track.writeframes(bytes(2 * 8000))


def check_turns(turns, mac, elora):
    updates = [turn.get('followups', []) for turn in turns]

    def update(index, state):
        if len(updates[index]) != 1:
            return False
        row = updates[index][0]
        return (row['mind'] == 'Elora' and row['state'] == state
                and row['actor'] == 'ben' and row['item'] == 'book'
                and (state == 'missing-role' or row.get('person') == 'sam'))

    facts = turns[-1].get('evidence', [])
    origins = {(f['op'], f['status'], f['source']['author']) for f in facts}
    return {
        'all_input_symbols': all(t['same_input_symbols'] for t in turns),
        'all_input_waveforms': all(t['same_input_waveform'] for t in turns),
        'all_output_waveforms': all(t['verified_audio'] for t in turns),
        'elicited_missing_relationship': update(0, 'missing-role') and '?' in updates[0][0]['reply'],
        'unrelated_item_quiet': not updates[1],
        'resolved_recipient': update(2, 'waiting'),
        'tentative_handoff': update(3, 'possible'),
        'confirmed_handoff': update(4, 'matched'),
        'identical_handoff_waveform': turns[4]['input_sha256'] == turns[5]['input_sha256'],
        'duplicate_quiet': not updates[5],
        'offline_explanation': bool(turns[-1]['answer'].get('explain')) and not updates[-1]
            and {(CODE['plan'], 2, elora), (CODE['relation'], 2, mac), (CODE['give'], 2, mac)} <= origins,
    }


def run(args):
    args.events = True
    args.initiative = True
    args.output.mkdir(parents=True, exist_ok=False)
    with Circuit(args) as pair, wave.open(str(args.output/'conversation.wav'), 'wb') as track:
        track.setparams((1, 2, 24000, 0, 'NONE', 'not compressed'))
        clips, turns, transfers = {}, [], []
        report = dict(devices=[pair.a.info, pair.b.info], circuit=dict(call=pair.call, pins=pair.pins),
                      input='synthetic English', turns=turns, transfers=transfers, checks={})
        try:
            script = SCRIPT.copy()
            if args.first:
                script[1] = ('Mac', 'Ava has the camera.', ('hold', 2, 'ava', 'camera', '', '', ''))
            for number, (label, sentence, expected) in enumerate(script, 1):
                device = pair.a if label == 'Mac' else pair.b
                offline = number == len(SCRIPT)
                if offline:
                    pair.a.close()
                    if pair.a.process.poll() is None:
                        raise RuntimeError('Mac worker still running.')
                    report['teacher_stopped_before_turn'] = number
                if sentence not in clips:
                    clips[sentence] = decode(device.command('fixture', text=sentence)['wav'])
                sound = clips[sentence]
                append_audio(track, sound)
                row = pair.turn(label, sound, share=not offline)
                transfers.extend(row.pop('transfers', []))
                turn = without_audio(row)
                turn.update(intended=sentence, same_input_symbols=row['tokens'] == encode_event(expected),
                            same_input_waveform=row['input_sha256'] == sha(sound), verified_audio=True)
                turns.append(turn)
                print(label, row['heard'], '→', row['reply'],
                      '✓' if turn['same_input_symbols'] else 'different input', flush=True)
                for response in [row, *row.get('followups', [])]:
                    if response is not row:
                        print('  ', response['mind'], response['state'], '→', response['reply'], flush=True)
                    voice = base64.b64decode(response['voice'], validate=True)
                    turn['verified_audio'] &= sha(voice) == response['voice_sha256']
                    append_audio(track, voice)
            report['checks'] = check_turns(turns, pair.a.author, pair.b.author)
        finally:
            (args.output/'trace.json').write_text(json.dumps(report, indent=2)+'\n')
        print(report['checks'], flush=True)
        if not all(report['checks'].values()):
            raise SystemExit('Some initiative checks failed. The report and recording are saved.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--target', required=True)
    parser.add_argument('--first', action='store_true', help='Use the original Ava distractor.')
    parser.add_argument('--host-key-alias')
    parser.add_argument('--remote-root', required=True)
    parser.add_argument('--output', required=True, type=Path)
    run(parser.parse_args())
