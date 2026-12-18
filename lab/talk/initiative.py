"""Translate native initiative decisions and ferry signed Fari exchanges."""
import re

from collective import connect, learn
from event_dialogue import EventPeer, complete_turn, describe, encode_event
from event_english import parse_event


def speak(change):
    state = change['state']
    a = change['answer']
    actor, item = change['actor'].title(), change['item']
    person = change.get('person', '').title()
    if state == 'missing-role':
        return f"Who is {actor}’s {change['role']}?"
    if state == 'waiting':
        if change.get('when'):
            return f"{person} is supposed to get the {item} {change['when']}. I’ll keep that in mind."
        return f"Has {actor} given the {item} to {person} yet?"
    if state == 'tentative':
        return f"{person} might be getting the {item}. I’ll wait for confirmation."
    if state == 'matched':
        caveat = " I don’t know when it happened." if a.get('unverified_time') else ''
        return f"That matches {actor}’s plan. {person} received the {item}." + caveat
    if state == 'possible':
        if not change.get('confirmable'):
            return f"I’m not certain the handoff of the {item} fits the plan. Could you check the reports?"
        return f"I heard {person} may have received the {item}. Can you confirm that handoff?"
    if state == 'prior-report':
        return f"I already knew about a handoff of the {item}. I can’t tell if it belongs to this plan."
    if state == 'different-time':
        return f"The dates for the {item} disagree. Could you check the date?"
    if state == 'check-identity':
        return f"I expected {change['expected'].title()} to get the {item}, but heard {person}. Are they the same person?"
    if state == 'different':
        return f"The {item} went to {person} instead of {change['expected'].title()}."
    if state == 'ambiguous':
        names = [name.title() for name in a['options']]
        return f"Who did you mean for the {item}, " + ', '.join(names[:-1]) + ' or ' + names[-1] + '?'
    if state == 'conflict':
        return f"The reports about the {item} disagree. Can you clarify what happened?"
    return f"I’m still missing information about the {item}."


def pending(items):
    lines = []
    for entry in items:
        if entry['state'] in ('matched', 'different'):
            continue
        person = entry.get('person', '').title() or 'their ' + entry.get('role', 'recipient')
        lines.append(f"{entry['actor'].title()} planned to give the {entry['item']} to {person}.")
    return ' '.join(lines) or 'I have no open plans.'


class InitiativePeer(EventPeer):
    def __init__(self, name):
        super().__init__(name, '--initiative-peer')

    def parse(self, text):
        key = re.sub(r"[.,!?]+$", "", text.lower().strip().replace('’', "'").replace(',', ''))
        op = None
        if key in ("what's still open", "what is still open", "any open plans", "what are you waiting for",
                   "what are you keeping track of", "what's pending", "what is pending"):
            op = 'pending'
        if not self.options and not self.missing_role and '?' not in text:
            if key in ('yes', 'yes he did', 'yes she did', 'yes they did', 'yes it happened', 'he did', 'she did'):
                op = 'confirm_handoff'
            elif key in ('no', 'not yet', 'no not yet', "i don't know", "i'm not sure"):
                op = 'not_yet'
        if op:
            return (op, 2, '', '', '', '', '')
        return parse_event(text, self.options, self.missing_role)

    def needs_review(self, text):
        return self.parse(text)[0] == 'confirm_handoff' or super().needs_review(text)

    def talk(self, text, names):
        fields = self.parse(text)
        tokens = encode_event(fields)
        response = self.local(tokens)
        self.turn = text, tokens
        context = self.options, self.missing_role
        row = self.render(response['answer'], names)
        row['changed'] = response.get('changed', False)
        if fields[0] == 'supply_name' and row['answer'].get('reason') == 'no-handoff':
            row['reply'] = 'Thanks. I’ll keep that tentative.' if fields[1] == 1 else 'Thanks for telling me.'
        if fields[0] == 'pending':
            self.options, self.missing_role = context
            row['reply'] = pending(self.inspect('intentions')['intentions'])
        return row

    def inspect(self, operation):
        result = self.command(operation)['initiative']
        followups = []
        for change in result.get('followups', []):
            answer = change['answer']
            self.options = answer.get('options', [])
            self.missing_role = answer.get('reason') == 'missing-role'
            facts = [dict(c, description=describe(c)) for c in answer.get('evidence', [])]
            followups.append(dict(change, reply=speak(change), mind=self.name, evidence=facts))
        return dict(requestable=result['requestable'], followups=followups,
                    intentions=[dict(item, mind=self.name) for item in result.get('intentions', [])])


def settle(row, listener, peer, controls=False):
    """Tick on accepted reports. Go selects topics and notices on both hosts."""
    row['followups'], row['intentions'] = [], []
    changed = row.get('changed') or row.get('before', {}).get('changed')
    for source, remote in [(listener, peer), (peer, listener)]:
        if source is None:
            continue
        operation = ('scan' if remote else 'offline') if changed else 'intentions'
        result = source.inspect(operation)
        while result['requestable']:
            if remote is None or len(row.get('transfers', [])) >= 160:
                raise RuntimeError('Unexpected initiative dependency.')
            row.setdefault('transfers', []).append(learn(source, remote, controls=controls))
            result = source.inspect('advance')
        row['intentions'].extend(result['intentions'])
        row['followups'].extend(result['followups'])
    return row


def turn(p, other, text, controls=False):
    names = {m.author:m.name for m in (p, other) if m}
    row = p.talk(text, names)
    if other:
        row = complete_turn(p, other, row, lambda: p.resume(names), controls)
    return settle(row, p, other, controls)


if __name__ == '__main__':
    with InitiativePeer('Mac') as a, InitiativePeer('Elora') as b:
        connect(a, b)
        print('Start a line with A or B. Enter /quit to leave.')
        while True:
            try:
                line = input('› ')
            except EOFError:
                break
            if line == '/quit':
                break
            label, _, message = line.partition(' ')
            if label.lower() in ('a', 'b') and message:
                p, other = (a, b) if label.lower() == 'a' else (b, a)
                row = turn(p, other, message)
                for utterance in [row, *row['followups']]:
                    print(utterance['mind'], utterance['reply'])
