"""Controlled text trials. Only the final offline request asks a question."""
from collections import Counter
import json
from pathlib import Path

from collective import connect
from event_dialogue import CODE, EventPeer
from event_trials import turn as passive_turn
from initiative import InitiativePeer, turn


# actor, possessive, role, recipient, counterfactual recipient, object
WORLDS = (
    ('Ben', 'his', 'brother', 'Sam', 'Finn', 'book'),
    ('Leo', 'his', 'sister', 'Maya', 'Nora', 'camera'),
    ('Ari', 'their', 'colleague', 'Lena', 'Omar', 'silver compass'),
    ('Kim', 'her', 'friend', 'June', 'Paul', 'sketchbook'),
    ('Nell', 'her', 'partner', 'Eli', 'Ada', 'raincoat'),
    ('Theo', 'his', 'cousin', 'Tara', 'Rory', 'model train'),
)
SCENARIOS = ('sequence', 'swapped', 'cancelled', 'early', 'interrupted', 'two_objects')


def trial(world, scenario, owner):
    actor, pronoun, role, recipient, alternate, item = world
    if scenario == 'swapped':
        recipient = alternate
    plan = f'{actor} plans to give the {item} to {pronoun} {role}.'
    kin = f"{recipient} is {actor}'s {role}."
    handoff = f'{actor} gave the {item} to {recipient}.'
    noise = 'Ava has the umbrella.'
    counts = Counter()
    frames = set()
    expected = {}

    with InitiativePeer('A') as a, InitiativePeer('B') as b:
        connect(a, b)
        assert a.author != b.author and a.process.pid != b.process.pid
        planner, witness = (b, a) if owner == 'B' else (a, b)

        def signature(entry):
            return (entry['mind'], entry['actor'], entry['item'], entry['state'],
                    entry.get('person') or '')

        def say(peer, text, *changes, offline=False):
            other = None if offline else (b if peer is a else a)
            row = turn(peer, other, text, controls=True)
            assert row['answer']['state'] != 'retry', (text, row['answer'])
            assert '?' not in text
            counts['statements'] += 1
            transfers = row.get('transfers', [])
            assert not offline or not transfers
            for exchange in transfers:
                assert exchange['matching_root'] and exchange['rejected_modified_and_replayed']
                frames.add(exchange['response']['id'])
                counts['signed_exchanges'] += 1
                counts['rejected_packets'] += 3  # altered request, altered reply, replay

            wanted = []
            for obj, state in changes:
                person = '' if state == 'missing-role' else recipient.lower()
                expected[obj] = (owner, actor.lower(), obj, state, person)
                wanted.append(expected[obj])
            updates = row['followups']
            assert sorted(map(signature, updates)) == sorted(wanted), (text, updates, wanted)
            active = [] if offline and peer is witness else sorted(expected.values())
            assert sorted(map(signature, row['intentions'])) == active, (text, row['intentions'], active)
            for update in updates:
                assert update['reply'].strip()
                if update['state'] == 'missing-role':
                    assert '?' in update['reply']
                if update['state'] in ('possible', 'matched'):
                    statuses = [e['status'] for e in update['evidence'] if e['op'] == CODE['give']]
                    assert statuses == ([1] if update['state'] == 'possible' else [2])
                counts[update['state']] += 1
            if not updates:
                counts['quiet_statements'] += 1

        if scenario == 'early':
            say(witness, kin)
            say(planner, plan, (item, 'waiting'))
            say(witness, handoff, (item, 'matched'))
        else:
            say(planner, plan, (item, 'missing-role'))

        if scenario in ('sequence', 'swapped'):
            say(witness, noise)
            say(witness, kin, (item, 'waiting'))
            # Stop the counterfactual after changing just the relationship.
            if scenario == 'sequence':
                say(witness, 'I think ' + handoff, (item, 'possible'))
                say(witness, handoff, (item, 'matched'))
                say(witness, handoff)
                witness.close()
                proof = turn(planner, None, 'How do you know?')
                assert not proof['followups'] and not proof.get('transfers')
                assert proof['answer'].get('explain') and proof['answer']['state'] == 'matched'
                facts = proof['evidence']
                assert {(f['op'], f['status'], f['source']['author']) for f in facts} == {
                    (CODE['plan'], 2, planner.author), (CODE['relation'], 2, witness.author),
                    (CODE['give'], 2, witness.author)}
                assert all(f['source']['frame'] in frames for f in facts
                           if f['source']['author'] == witness.author)
                counts['offline_explanations'] += 1
        elif scenario == 'cancelled':
            del expected[item]
            say(planner, f'{actor} cancelled the plan for the {item}.')
            say(witness, kin)
            say(witness, handoff)
        elif scenario == 'interrupted':
            say(witness, kin, offline=True)
            say(witness, handoff, offline=True)
            say(planner, noise, offline=True)
            say(witness, 'Jules has the atlas.', (item, 'matched'))
        elif scenario == 'two_objects':
            say(planner, f'{actor} plans to give the atlas to {pronoun} {role}.',
                ('atlas', 'missing-role'))
            say(witness, kin, (item, 'waiting'), ('atlas', 'waiting'))
            say(witness, f'{actor} gave the atlas to {recipient}.', ('atlas', 'matched'))
            say(witness, handoff, (item, 'matched'))
        assert counts['signed_exchanges'] > 0
    return counts


def controls():
    # Same words and order in every replay. Only the policy and connectivity
    # change. The initiator hears just the first statement.
    script = ["Ben plans to give the book to his brother.", "Sam has the camera.",
              "Sam is Ben's brother.", "I think Ben gave the book to Sam.",
              "Ben gave the book to Sam.", "Ben gave the book to Sam."]
    outcomes = {}
    for mode in ('passive', 'isolated', 'connected'):
        peer = EventPeer if mode == 'passive' else InitiativePeer
        speak = passive_turn if mode == 'passive' else turn
        with peer('A') as a, peer('B') as b:
            connect(a, b)
            states = []
            for i, line in enumerate(script):
                p, other = (b, a) if i == 0 else (a, b)
                result = speak(p, None if mode == 'isolated' else other, line)
                if mode != 'connected':
                    assert not result.get('transfers')
                states.extend(change['state'] for change in result.get('followups', []))
                if mode == 'passive':
                    assert '?' not in result['reply']
            outcomes[mode] = states
    assert outcomes == dict(passive=[], isolated=['missing-role'],
                            connected=['missing-role', 'waiting', 'possible', 'matched'])
    return outcomes


def recordings():
    """Tie the explanation and topic sequence to the separately audited frames."""
    from initiative_audio import SCRIPT, check_turns, encode_event
    from language import name_tokens
    root = Path(__file__).parent / 'initiative-evidence'
    for folder in (root, root/'first'):
        data = json.loads((folder/'trace.json').read_text())
        mac, elora = [device['author'] for device in data['devices']]
        turns = data['turns']
        assert mac != elora and len(turns) == 7 and data['teacher_stopped_before_turn'] == 7
        checks = check_turns(turns, mac, elora)
        assert checks == data['checks']
        assert all(v for k,v in checks.items() if k != 'all_input_symbols')
        assert checks['all_input_symbols'] == (folder == root)
        for i, (row, (speaker, sentence, expected)) in enumerate(zip(turns, SCRIPT)):
            if i == 1 and folder != root:
                assert row['heard'] == 'ova has the camera' and not row['same_input_symbols']
                continue
            assert row['mind'] == speaker and row['intended'] == sentence
            assert row['tokens'] == encode_event(expected)
        # Only the book and Ben's brother should be queried. Each reply is
        # empty or contains just the expected direct claim, never the camera.
        scopes = [name_tokens('book') + [0,0], [0] + name_tokens('ben') + name_tokens('brother')]
        assert len(data['transfers']) == 12
        seen = set()
        for i,exchange in enumerate(data['transfers']):
            n, role = divmod(i, 2)
            query, reply = exchange['request'], exchange['response']
            assert query['sender'] == elora and reply['sender'] == mac
            assert query['tokens'] == [431, *scopes[role]]
            facts = []
            if role and n >= 2:
                facts = turns[2]['tokens']
            if not role and n >= 3:
                facts = turns[n]['tokens']
            assert reply['tokens'] == [432, *scopes[role], int(bool(facts)), *facts]
            if facts:
                seen.add(reply['id'])
        assert all(f['source']['frame'] in seen for f in turns[-1]['evidence']
                   if f['source']['author'] == mac)


def boundaries():
    with InitiativePeer('A') as a, InitiativePeer('B') as b:
        connect(a, b)

        def say(p, text, *states):
            row = turn(p, b if p is a else a, text)
            assert [x['state'] for x in row['followups']] == list(states), (text, row['followups'])
            return row

        def clear():
            # Clear the planning mind before removing the witness's reports.
            say(b, 'Reset')
            say(a, 'Reset')

        say(b, 'Ben plans to give the book to his brother.', 'missing-role')
        say(b, 'I’m not sure.')
        assert 'book' in say(b, 'What’s still open?')['reply']
        say(b, 'Sam.', 'waiting')
        say(b, 'Not yet.')
        assert say(b, 'Yes.')['answer']['state'] == 'retry'
        say(a, 'I think Ben gave the book to Sam.', 'possible')
        say(b, 'Yes, he did.', 'matched')
        assert 'no open' in say(b, 'What’s still open?')['reply']
        clear()
        say(b, 'Ben will give the book to Sam.', 'waiting')
        say(b, 'Ben cancelled the plan for the book.')
        assert say(b, 'Yes.')['answer']['state'] == 'retry'
        assert say(b, 'Who has the book?')['answer']['state'] == 'unknown'
        clear()
        say(a, 'Ben gave the book to Sam.')
        say(b, 'Ben will give the book to Sam tomorrow.', 'prior-report')
        assert say(b, 'Did Ben follow through?')['answer']['reason'] == 'prior-report'
        clear()
        say(b, 'Ben will give the book to Sam.', 'waiting')
        say(a, 'Ben gave the book to Finn.', 'check-identity')
        say(b, 'No, they are different people.', 'different')
        say(a, 'Actually Ben gave the book to Sam.', 'matched')
        b.command('forget-peer')
        assert turn(b, None, 'How do you know?')['answer']['state'] == 'no-proof'
        assert turn(b, None, 'What’s still open?')['intentions'][0]['state'] == 'waiting'
        clear()
        say(b, 'Ben will give the book to his brother.', 'missing-role')
        say(b, 'Ben will give the map to his brother.', 'missing-role')
        say(a, "Sam is Ben's brother.", 'waiting', 'waiting')
        assert say(b, 'Yes.')['answer']['state'] == 'retry'
        say(b, 'Ben gave the map to Sam.', 'matched')
        summary = say(b, 'Any open plans?')['reply']
        assert 'book' in summary and 'map' not in summary
        clear()
        say(b, 'Ben will give the book to Sam tomorrow.', 'waiting')
        assert say(b, 'Yes.')['answer']['state'] == 'retry'
        say(a, 'Ben gave the book to Sam yesterday.', 'different-time')
        clear()
        for item in ('book','map','lamp','camera','key','watch'):
            say(b, f'Ben will give the {item} to Sam.', 'waiting')
        assert say(b, 'Ben will give the coat to Sam.')['answer']['state'] == 'full'
        say(b, 'Ben cancelled the plan for the book.')
        say(b, 'Ben will give the coat to Sam.', 'waiting')


def check():
    recordings()
    boundaries()
    totals, scenarios, planners = Counter(), Counter(), Counter()
    for world in WORLDS:
        for owner in ('B', 'A'):
            for scenario in SCENARIOS:
                totals.update(trial(world, scenario, owner))
                scenarios[scenario] += 1
                planners[owner] += 1
    print(json.dumps(dict(worlds=len(WORLDS), fresh_pairs=sum(planners.values()),
                          planning_mind=planners, scenarios=scenarios, totals=totals,
                          identical_input_controls=controls()), indent=2))


if __name__ == '__main__':
    check()
