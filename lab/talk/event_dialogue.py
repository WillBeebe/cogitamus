"""Render a native event answer and deliver its requests over signed Fari."""
from collective import Peer, learn
from event_english import parse_event
from language import name_tokens

OPS = """relation hold plan cancel give recipient holder has done happened kin when
         why choose reset help thanks hello retry correct_relation correct_give gave_to
         same_person different_people previous supply_name unsure confirm_handoff not_yet pending""".split()
CODE = {name: number for number, name in enumerate(OPS, 401)}
LABEL = {code: name for name, code in CODE.items()}


def encode_event(fields):
    op, status, *names = fields
    tokens = [CODE[op], status]
    for value in names:
        tokens.extend(name_tokens(value))
    return tokens


def describe(fact):
    actor = fact['actor'].title()
    item = 'the ' + fact.get('item', '')
    target = fact.get('target', '').title() or f"their {fact.get('role', '')}"
    when = ' ' + fact['when'] if fact.get('when') else ''
    op = LABEL[fact['op']]
    if op in ('same_person', 'different_people'):
        relationship = 'the same person' if op == 'same_person' else 'different people'
        return f'{actor} and {target} are {relationship}'
    if op == 'relation':
        return f"{target} is {actor}’s {fact['role']}"
    if op == 'hold':
        return f"{actor} has {item}"
    if op == 'give':
        return f"{actor} gave {item} to {target}{when}"
    if op == 'plan':
        return f"{actor} plans to give {item} to {target}{when}"
    return f"{actor} cancelled the plan for {item}"


def explanation(evidence, names, author):
    if not evidence:
        return "I don’t have a report that settles that."
    parts = []
    for fact in evidence[:4]:
        origin = fact['source']['author']
        speaker = 'You' if origin == author else names.get(origin, 'The other mind')
        verb = 'suggested' if fact['status'] == 1 else 'told me'
        parts.append(f"{speaker} {verb} that {fact['description']}.")
    if len(evidence) > 4:
        parts.append('The other reports are on screen.')
    return ' '.join(parts)


def render_event(answer, evidence, names, author):
    state = answer['state']
    q = answer['question']
    op = LABEL.get(q['op'])
    person = answer.get('person', '').title()
    item = q.get('item', 'item')
    reason = answer.get('reason')
    if answer.get('explain'):
        text = explanation(evidence, names, author)
        if reason == 'match' and op == 'done':
            text += ' The giver, item and recipient match the plan.'
        if state == 'possible':
            text += ' At least one of those reports is uncertain.'
        return text
    simple = {
        'hello': 'Hi. What happened?',
        'help': 'Tell me who has something, who plans to give it away, or who actually received it.',
        'thanks': 'You’re welcome.',
        'open': 'That’s okay. I’ll leave that open.',
        'intentions': 'I have no open plans.',
        'cleared': 'I’ve cleared my memory.',
        'full': 'I’m out of room for new reports.',
        'retry': 'Could you rephrase that? Try naming the person and the item.',
        'no-proof': 'Ask me a question first so I can explain my answer.',
        'need-item': 'Which item do you mean?',
        'need-person': 'Who do you mean? Please say their name.',
        'conflict': 'The reports disagree. Could you check who gave the item to whom?' if reason == 'handoffs'
                    else 'I have conflicting reports about that. Can you correct one of them?',
    }
    if state in simple:
        return simple[state]
    if state == 'check-identity':
        expected = answer['expected'].title()
        return f'I heard {expected} in the plan and {person} in the handoff. Are they the same person?'
    if state == 'ambiguous':
        choices = [name.title() for name in answer['options']]
        return 'Which person do you mean, ' + ', '.join(choices[:-1]) + ' or ' + choices[-1] + '?'
    if state == 'unknown':
        if reason == 'prior-report':
            return 'I already knew of that handoff when I heard the plan. I can’t tell whether it was the same event.'
        if reason == 'different-time':
            return 'The handoff I heard about has a different date. Was that the one you meant?'
        if reason == 'missing-role':
            if op == 'kin':
                return 'I don’t know yet. Can you tell me their name?'
            return f"Who is {q['actor'].title()}’s {q['role']}?"
        if reason == 'missing-plan':
            return f"I haven’t heard about a plan for the {item}."
        if reason == 'no-handoff':
            return f"I haven’t heard about that handoff of the {item} yet."
        if reason == 'missing-time':
            return 'I know about the plan, but I don’t know when.'
        return f"I don’t know who has the {item} yet."
    if op in ('relation', 'plan', 'hold', 'cancel', 'give', 'correct_give', 'correct_relation'):
        if q['status'] == 1:
            return 'You think ' + describe(q) + '. I’ll keep that tentative.'
        return 'Got it. ' + describe(q) + '.'
    tentative = state == 'possible'
    if reason == 'cancel':
        return 'The plan may have been cancelled.' if tentative else 'That plan was cancelled.'
    if op == 'when':
        return ('Possibly ' if tentative else 'It was planned for ') + answer['time'] + '.'
    if op == 'kin':
        return ('I think it’s ' if tentative else 'That’s ') + person + '.'
    if op == 'recipient':
        when = ' ' + answer['time'] if answer.get('time') else ''
        verb = 'might get' if tentative else 'is supposed to get'
        return f"{person} {verb} the {item}{when}."
    if op in ('done', 'gave_to'):
        if reason == 'different':
            return ('I heard a possible handoff to ' if tentative else 'The reported handoff was to ') + person + ' instead.'
        if tentative:
            return 'Possibly. I have a tentative report of a handoff to ' + person + '.'
        if op == 'done':
            if answer.get('unverified_time'):
                return f'The handoff to {person} matches the plan, but I don’t know when it happened.'
            return f"Yes, the handoff to {person} matches the plan."
        return f"Yes, {person} received the {item}."
    if op == 'happened':
        events = list(dict.fromkeys(e['description'] for e in evidence if e['op'] == CODE['give']))
        return ('I’m unsure, but I heard this. ' if tentative else '') + '. '.join(events[:4]) + '.'
    if op == 'previous':
        verb = 'may have had' if tentative else 'had'
        return f"{person} {verb} the {item} just before that."
    prefix = ''
    if op == 'has' and not tentative:
        prefix = 'Yes. ' if answer.get('matches_name') else 'As far as I know, no. '
    verb = 'may have' if tentative else 'has'
    return f"{prefix}{person} {verb} the {item}."


class EventPeer(Peer):
    def __init__(self, name, mode='--event-peer'):
        super().__init__(name, mode)
        self.options = []
        self.missing_role = False
        self.turn = None

    def needs_review(self, text):
        op = parse_event(text, self.options, self.missing_role)[0]
        return op in {'relation', 'hold', 'plan', 'cancel', 'give', 'reset', 'choose',
                      'correct_relation', 'correct_give', 'supply_name'}

    def talk(self, text, names):
        tokens = encode_event(parse_event(text, self.options, self.missing_role))
        result = self.local(tokens)
        self.turn = (text, tokens)
        return self.render(result['answer'], names)

    def resume(self, names):
        return self.render(self.command('resume')['answer'], names)

    def render(self, answer, names):
        heard, tokens = self.turn
        if answer['state'] != 'retry':
            self.options = answer.get('options', [])
            self.missing_role = answer.get('reason') == 'missing-role'
        evidence = [dict(fact, description=describe(fact)) for fact in answer.get('evidence', [])]
        return dict(mind=self.name, heard=heard, tokens=tokens, answer=answer, evidence=evidence,
                    requestable=answer['requestable'], reply=render_event(answer, evidence, names, self.author))


def complete_turn(learner, teacher, before, resume, controls=False):
    """Transport only. Each next dependency comes from the native peer."""
    row = before
    transfers = []
    while row['requestable']:
        if len(transfers) >= 25:
            raise RuntimeError('Exceeded the number of dependencies in one bounded turn.')
        transfers.append(learn(learner, teacher, controls=controls))
        row = resume()
    if transfers:
        row['before'] = before
        row['transfers'] = transfers
    return row
