"""Counterfactual and reference tests for native handoff conversations."""
import hashlib
import json
import sys
import wave
from collections import Counter
from pathlib import Path

from collective import connect
from event_dialogue import EventPeer, complete_turn, CODE


def turn(learner, other, text, controls=False):
    names = {p.author: p.name for p in (learner, other) if p}
    before = learner.talk(text, names)
    if other is None:
        return before
    return complete_turn(learner, other, before, lambda: learner.resume(names), controls)


def trial(actor, role, recipient, item, alternate, variant):
    """Withhold one side, then change one variable at a time."""
    passed = []
    with EventPeer('A') as a, EventPeer('B') as b:
        connect(a, b)
        assert a.author != b.author and a.process.pid != b.process.pid

        def ask(p, text, state, person=None, other=None, controls=False):
            row = turn(p, other, text, controls)
            answer = row['answer']
            assert answer['state'] == state, (text, answer, state)
            if person:
                assert answer.get('person') == person.lower(), (text, answer, person)
            return row

        kin = f"{recipient} is {actor}'s {role}."
        plan = f"{actor} plans to give the {item} to their {role} tomorrow."
        handoff = f"{actor} handed the {item} to {recipient}."
        recipient_question = ['Who is going to get the ', 'Who is supposed to receive the ',
                              'Who will get the '][variant % 3] + item + '?'
        holder = 'Who has it now?'
        done = f'Did {actor} follow through?'
        ask(a, kin, 'recorded')
        ask(a, f"{alternate} is Jules's {role}.", 'recorded')
        ask(a, f'{actor} has the {item}.', 'recorded')
        ask(b, plan, 'planned')
        ask(a, recipient_question, 'unknown')
        ask(b, recipient_question, 'unknown')
        passed.append('neither_alone_resolved_recipient')
        joined = ask(b, recipient_question, 'planned', recipient, a, True)
        assert len(joined['transfers']) == 2
        assert joined['answer']['time'] == 'tomorrow'
        proof = ask(b, 'How do you know?', 'planned')['evidence']
        assert [e['source']['author'] for e in proof] == [b.author, a.author]
        assert proof[1]['source']['frame'] == joined['transfers'][1]['response']['id']
        passed.append('resolved_with_signed_sources')
        # Reverse the direction: the other mind can obtain the plan alone.
        ask(a, recipient_question, 'planned', recipient, b)
        passed.append('reverse_direction')
        ask(b, holder, 'reported', actor)
        ask(b, done, 'unknown')
        ask(b, f'{actor} cancelled the plan.', 'cancelled')
        ask(b, done, 'cancelled')
        ask(b, holder, 'reported', actor)
        passed.append('intent_and_cancellation_preserved_holder')
        ask(b, plan, 'planned')
        ask(a, f"Actually, {alternate} is {actor}'s {role}.", 'recorded')
        changed = ask(b, recipient_question, 'planned', alternate, a)
        assert changed['tokens'] == joined['tokens']
        passed.append('relationship_swap_changed_answer')
        ask(a, f"Actually, {kin}", 'recorded')
        ask(a, f'{actor} handed the green umbrella to {recipient}.', 'recorded')
        ask(b, done, 'unknown', other=a)
        passed.append('unrelated_handoff_ignored')
        ask(a, handoff, 'recorded')
        ask(b, holder, 'reported', recipient, a)
        ask(b, done, 'matched', recipient, a)
        passed.append('matched_handoff')
        ask(a, f'{recipient} passed the {item} to {alternate}.', 'recorded')
        ask(b, holder, 'reported', alternate, a)
        ask(b, 'And before that?', 'reported', recipient)
        ask(b, done, 'matched', recipient, a)
        passed.append('onward_handoff_kept_prior_event')
        a.close()
        ask(b, holder, 'reported', alternate)
        ask(b, done, 'matched', recipient)
        passed.append('answered_after_disconnect')
        b.command('forget-peer')
        ask(b, 'How do you know?', 'no-proof')
        ask(b, holder, 'need-item')
        ask(b, recipient_question, 'unknown')
        ask(b, f'Who has the {item}?', 'unknown')
        passed.append('forgot_imports_and_proof')
        return dict(actor=actor, item=item, role=role, expected=recipient,
                    swapped=alternate, controls=passed,
                    rejected=sum(3 for t in joined['transfers'] if t['rejected_modified_and_replayed']))


def boundaries():
    with EventPeer('A') as a, EventPeer('B') as b:
        connect(a, b)
        def say(p, text, state, other=None):
            result = turn(p, other, text)
            assert result['answer']['state'] == state, (text, result['reply'], state)
            return result['answer']
        say(a, "Maya is Leo's sister.", 'recorded')
        say(a, "Nora is Leo's sister.", 'recorded')
        say(b, 'Leo plans to give the camera to his sister.', 'planned')
        ambiguity = say(b, 'Who will get it?', 'ambiguous', a)
        assert ambiguity['options'] == ['maya', 'nora']
        assert say(b, 'The second one.', 'planned')['person'] == 'nora'
        say(a, "Actually, Maya is Leo's sister.", 'recorded')
        assert say(b, 'Who is getting it?', 'planned', a)['person'] == 'maya'
        say(b, 'Does she have it?', 'unknown')
        say(b, 'Leo has the camera.', 'recorded')
        invalid = ['Leo did not give it to Maya.', 'If Leo gave it to Maya', 'Leo never gave it to Maya.',
                   'Leo might not give it to Maya.', 'Leo gave the camera to Maya?',
                   'Leo gave it to Maya tomorrow.', 'Would Leo give it to Maya?']
        for sentence in invalid:
            say(b, sentence, 'retry')
        say(b, 'Did Leo give it to Maya?', 'unknown')
        assert say(b, 'Who has it?', 'reported')['person'] == 'leo'
        say(a, 'I think Leo gave the camera to Maya.', 'recorded')
        say(b, 'Did Leo follow through?', 'possible', a)
        say(b, 'Who has it?', 'possible')
        say(a, 'Actually Leo gave the camera to Maia.', 'recorded')
        say(b, 'Did Leo follow through?', 'check-identity', a)
        say(b, 'No, they are different people.', 'different')
        say(b, 'Did Leo follow through?', 'different', a)
        say(a, 'Actually Leo gave the camera to Tessa.', 'recorded')
        say(b, 'Did Leo follow through?', 'check-identity', a)
        say(b, 'Yes, they are the same person.', 'matched')
        proof = say(b, 'How do you know?', 'matched')
        assert proof['evidence'][-1]['op'] == CODE['same_person']
        assert say(b, 'Does Maya have it?', 'reported', a)['matches_name']
        say(b, 'Did Leo give the camera to Maya?', 'matched')
        say(b, 'Did Leo give the camera to Nora?', 'different')
        say(b, 'Leo gave the camera to Ralph.', 'recorded')
        say(b, 'Who has it?', 'conflict')
        say(b, 'Did Leo follow through?', 'conflict')
        say(a, 'Reset', 'cleared')
        assert say(b, 'Who has it?', 'reported', a)['person'] == 'ralph'
        say(b, 'Reset', 'cleared')
        say(b, 'Dia will give the model train to her cousin.', 'planned')
        assert say(b, 'Who is it for?', 'unknown')['reason'] == 'missing-role'
        for answer in ('Unknown', 'Unsure', 'Nope', 'None', 'I don’t know'):
            say(b, answer, 'open')
        assert say(b, 'Her name is Esme.', 'planned')['person'] == 'esme'
        assert say(a, 'Who is Dia’s cousin?', 'reported', b)['person'] == 'esme'
        assert say(a, 'Who is Ben’s brother?', 'unknown', b)['reason'] == 'missing-role'
        say(a, 'I’m not sure.', 'open')
        say(b, 'Ben plans to give the atlas to his brother.', 'planned')
        say(b, 'Who is getting the atlas?', 'unknown', a)
        assert say(a, 'I think it’s Sam.', 'possible')['person'] == 'sam'
        assert say(b, 'Who is getting the atlas?', 'possible', a)['person'] == 'sam'
        say(a, 'Sam is Ben’s brother.', 'recorded')
        assert say(b, 'Who is getting the atlas?', 'planned', a)['person'] == 'sam'
        say(b, 'Reset', 'cleared')
        say(b, 'I think Ada is Kim’s colleague.', 'recorded')
        say(b, 'Kim will give the atlas to her colleague tomorrow.', 'planned')
        say(b, 'Who is getting the atlas?', 'possible')
        say(b, 'Kim gave the atlas to Ada yesterday.', 'recorded')
        assert say(b, 'Did Kim follow through?', 'unknown')['reason'] == 'different-time'
        say(b, 'Ada gave the atlas to Kim.', 'recorded')
        say(b, 'Who has it?', 'conflict')
        say(b, 'Reset', 'cleared')
        say(a, 'Leo gave the book to Maya.', 'recorded')
        say(b, 'Leo plans to give the book to Maya tomorrow.', 'planned')
        say(b, 'Leo cancelled the plan to give the book to Nora.', 'retry')
        assert say(b, 'Did Leo follow through?', 'matched', a)['unverified_time']
        assert say(b, 'Who has the book?', 'reported')['person'] == 'maya'
        say(b, 'She gave it to Ruth.', 'recorded')
        history = say(b, 'What happened to the book?', 'reported', a)
        assert [e['actor'] for e in history['evidence'] if e['op'] == CODE['give']] == ['leo','maya']
        assert say(b, 'Who has it?', 'reported')['person'] == 'ruth'
        return dict(unsupported_inputs_rejected=len(invalid), multiple_people='clarified',
                    identity=['distinct', 'reopened', 'same'], missing_name='resumed and shared',
                    uncertain_link='possible',
                    contradictory_transfer='conflict', inconsistent_time='unknown', cycle='conflict')


def check_recordings():
    # The Fari audit checks frames. These separate checks bind the repeated
    # question to the saved audio and the transcript to its intended controls.
    root = Path(__file__).parent / 'event-evidence'
    for folder in (root, root / 'first', root / 'clarified'):
        rows = json.loads((folder / 'trace.json').read_text())['turns']
        clip = (folder / 'question.wav').read_bytes()
        digest = hashlib.sha256(clip).hexdigest()
        assert all(rows[i]['input_sha256'] == digest for i in (6, 8, -1))
        with wave.open(str(folder / 'question.wav')) as question:
            pcm = question.readframes(question.getnframes())
        with wave.open(str(folder / 'conversation.wav')) as track:
            assert track.readframes(track.getnframes()).count(pcm) == 3
        if folder == root:
            assert all(t['same_input_symbols'] for t in rows)
            assert [rows[i]['answer']['person'] for i in (6, 8, -1)] == ['ben', 'sam', 'sam']
            assert rows[9]['answer']['unverified_time']
        else:
            assert sum(not t['same_input_symbols'] for t in rows) == 3
            if folder.name == 'clarified':
                assert rows[9]['answer']['state'] == 'check-identity'
                assert rows[10]['answer']['state'] == 'matched'


def check():
    check_recordings()
    rows = []
    groups = [('Leo', 'sister', 'Maya', 'Nora'), ('Ben', 'brother', 'Sam', 'Finn'),
              ('Ari', 'colleague', 'Lena', 'Omar'), ('Kim', 'friend', 'June', 'Paul'),
              ('Nell', 'partner', 'Eli', 'Ada'), ('Theo', 'cousin', 'Tara', 'Rory')]
    for actor, role, recipient, alternate in groups:
        for item in ('camera', 'silver compass', 'sketchbook', 'raincoat'):
            rows.append(trial(actor, role, recipient, item, alternate, len(rows)))
    counts = Counter(control for row in rows for control in row.pop('controls'))
    rejected = sum(row.pop('rejected') for row in rows)
    print(json.dumps(dict(worlds=len(rows), passed=counts, rejected_packets=rejected,
                          boundary_checks=boundaries(), cases=rows), indent=2))


def interactive():
    with EventPeer('Mac') as a, EventPeer('Elora') as b:
        connect(a, b)
        print('Start with A or B and a sentence. Use /quit to leave.')
        while True:
            try:
                line = input('› ').strip()
            except (EOFError, KeyboardInterrupt):
                return
            if line == '/quit':
                return
            name, _, prompt = line.partition(' ')
            if name.lower() in ('a', 'b') and prompt:
                p, other = (a, b) if name.lower() == 'a' else (b, a)
                print(p.name, turn(p, other, prompt)['reply'])


if __name__ == '__main__':
    if sys.argv[1:] == ['check']:
        check()
    else:
        interactive()
