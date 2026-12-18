"""Exercise real speech input and output on two independent SSH endpoints."""
import argparse
import base64
import json
from pathlib import Path
import wave

import numpy as np

from device import Circuit, decode, report_row
from dialogue import samples
from event_dialogue import encode_event
from event_english import parse_event


def script(actor, person, role, item):
    return [
        ('Mac', f"{person} is {actor}'s {role}."),
        ('Mac', f'{actor} has the {item}.'),
        ('Elora', f'{actor} plans to give the {item} to his {role} tomorrow.'),
        ('Elora', f'Who is going to get the {item}?'),
        ('Elora', 'When is that supposed to happen?'),
        ('Elora', f'Does {person} have it yet?'),
        ('Elora', 'Who has it now?'),
        ('Mac', f'{actor} gave the {item} to {person}.'),
        ('Elora', 'Who has it now?'),
        ('Elora', f'Did {actor} follow through?'),
        ('Elora', 'How do you know?'),
        ('Elora', 'Who has it now?'),
    ]


def run(args):
    args.events = True
    with Circuit(args) as pair:
        names = (args.actor, args.person, args.role, args.item)
        owner, recipient = args.actor.lower(), args.person.lower()
        clips, turns, transfers, track = {}, [], [], []
        lines = script(*names)
        for i, (label, sentence) in enumerate(lines):
            device = pair.a if label == 'Mac' else pair.b
            if sentence == 'How do you know?':
                pair.a.close()
                assert pair.a.process.poll() is not None
                stopped = i + 1
            if sentence not in clips:
                clips[sentence] = decode(device.command('fixture', text=sentence)['wav'])
            sound = clips[sentence]
            row = pair.turn(label, sound, share=(label == 'Elora' and i < 10))
            if i == 9 and row['answer']['state'] == 'check-identity' and args.confirm_identity:
                lines.insert(10, ('Elora', 'Yes, they are the same person.'))
            transfers.extend(row.pop('transfers', []))
            options = turns[-1]['answer'].get('options', []) if turns else []
            exact = row['tokens'] == encode_event(parse_event(sentence, options))
            print(label, row['heard'], '→', row['reply'], '✓' if exact else 'different input', flush=True)
            turns.append(dict(report_row(row), intended=sentence, same_input_symbols=exact))
            for part in (sound, base64.b64decode(row['voice'])):
                rate, data = samples(part)
                assert rate == 24000
                track.extend([data, np.zeros(rate//3, dtype='<i2')])
        answers = [row['answer'] for row in turns]
        checks = {
            'resolved_relationship': answers[3].get('person') == recipient and answers[3]['state'] == 'planned',
            'remembered_time': answers[4].get('time') == 'tomorrow',
            'plan_kept_holder': answers[5].get('person') == answers[6].get('person') == owner,
            'handoff_changed_holder': answers[8].get('person') == recipient,
            'matched_plan': answers[-3]['state'] == 'matched',
            'attributed_after_disconnect': answers[-2].get('explain', False) and
                {c['source']['author'] for c in turns[-2]['evidence']} == {pair.a.author, pair.b.author},
            'retained_after_disconnect': answers[-1].get('person') == recipient,
            'same_question_waveform': len({turns[j]['input_sha256'] for j in (6, 8, -1)}) == 1,
        }
        report = dict(devices=[pair.a.info, pair.b.info], circuit=dict(call=pair.call, pins=pair.pins),
                      transfers=transfers, turns=turns, checks=checks, input='synthetic English',
                      teacher_stopped_before_turn=stopped)
        args.output.mkdir(parents=True, exist_ok=False)
        (args.output/'trace.json').write_text(json.dumps(report, indent=2)+'\n')
        (args.output/'question.wav').write_bytes(clips['Who has it now?'])
        with wave.open(str(args.output/'conversation.wav'), 'wb') as wav:
            wav.setparams((1, 2, 24000, 0, 'NONE', 'not compressed'))
            wav.writeframes(np.concatenate(track).tobytes())
        print(checks, flush=True)
        if not all(checks.values()):
            raise SystemExit('Some conversation checks failed. The report and recordings are saved.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--target', required=True)
    parser.add_argument('--host-key-alias')
    parser.add_argument('--remote-root', required=True)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--actor', default='Ben')
    parser.add_argument('--person', default='Sam')
    parser.add_argument('--role', default='brother')
    parser.add_argument('--item', default='book')
    parser.add_argument('--confirm-identity', action='store_true',
                        help='Simulate a speaker confirming the two readings of one name.')
    run(parser.parse_args())
