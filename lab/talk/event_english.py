"""Bounded English grammar for possession, handoffs, plans and family ties.

Only the native peer resolves an omitted participant or item. The adapter
leaves those slots empty, including when it hears a follow-up pronoun.
"""
import re

from english import canonical, valid


TENTATIVE, REPORTED = 1, 2
PERSON = r"[a-z]+(?:[-'][a-z]+)*"
ROLE = (r"(?:sister|brother|mother|father|daughter|son|parent|child|sibling|"
        r"wife|husband|partner|aunt|uncle|cousin|nephew|niece|neighbor|friend|"
        r"colleague|coworker|teacher|student|manager|assistant|teammate)")
TRANSFER = r"(?:give|hand|pass|deliver)"
PAST = r"(?:gave|handed|passed|delivered)"
FUTURE = r"(?:plans? to|intends? to|wants? to|is (?:going|planning|hoping) to|will)"
DAY = r"(?:monday|tuesday|wednesday|thursday|friday|saturday|sunday)"
TIME = re.compile(
    rf" (?:on )?((?:tomorrow|today|yesterday|this)(?: morning| afternoon| evening| night)?"
    rf"|tonight|later|(?:next |last )?(?:{DAY}|week|month)|last night)$"
)
NEGATIVE = re.compile(
    r"\b(?:no|not|never|none|nobody|nothing|if|unless|assuming|suppose|imagine|"
    r"without|whether|except|but|or|and|nor|cannot|neither|hardly|almost|barely|"
    r"would|should|could|(?:is|are|was|were|has|have|had|ca|wo|does|do|did|could|would|should)n'?t)\b"
)
RESERVED = set("""
    i me my our you your we he him his she her hers they them their theirs it its
    this these those that a an the there here someone anyone nobody somebody
    has have had gave give gives given handed hand passed pass sent send plans
    planned plan going intends wants will still currently actually really already
    yet just now today tomorrow yesterday tonight later again for of as after
    before sometime said says heard think thinks seems probably possible perhaps
    supposed apparently sure do does did may be been everyone every
    right neither else too doubt monday tuesday wednesday
    thursday friday saturday sunday next last soon unknown unsure nope uncertain
    dunno nah yep great perfect forgot sorry unclear correct okay ok
""".split())


def _event(op, status=REPORTED, actor='', item='', target='', role='', when=''):
    return op, status, actor, item, target, role, when


def _person(raw):
    if not re.fullmatch(PERSON, raw) or not valid(raw) or raw in RESERVED or raw.endswith("'s"):
        raise ValueError('Expected a named person')
    return raw


def _actor(raw):
    return '' if raw in ('he', 'she', 'they') else _person(raw)


def _item(raw):
    if raw in ('it', 'them', 'that', 'this', 'those', 'that one', 'the same one'):
        return ''
    value = canonical(raw)
    if not valid(value) or RESERVED.intersection(value.split()):
        raise ValueError('Expected a specific item')
    return value


def _owner(raw):
    # Spoken possessives can be transcribed as "Leo's", "Leo s" or "Leos".
    for ending in ("'s", " s", "s"):
        if raw.endswith(ending):
            return _person(raw[:-len(ending)])
    raise ValueError('Expected a possessive')


def _choice(text, options):
    value = re.sub(r"^(?:i meant |i mean |it is |it's |i choose )", '', text)
    value = canonical(value)
    ordinal = re.sub(r' (?:one|option)$', '', value)
    index = {'first': 0, 'second': 1, 'third': 2, 'last': -1}.get(ordinal)
    if index is not None and index < len(options):
        return options[index].lower()
    for option in options:
        if option.lower() in (value, text):
            return option.lower()
    return None


def _query(text):
    match = lambda pattern: re.fullmatch(pattern, text)
    if match(r"(?:and )?(?:before that|who had it before(?: that)?|who gave it to (?:him|her|them))"):
        return _event('previous')
    if m := match(r"who had (.+?) (?:before|before that|previously)"):
        return _event('previous', item=_item(m[1]))
    if match(r"(?:and )?(?:now|what about now|who has it|who has it now)"):
        return _event('holder')
    if m := match(r"who is (.+?) (?:meant )?for"):
        return _event('recipient', item=_item(m[1]))
    if match(r"(?:how (?:do|did) you know(?: that)?|why(?: is that)?|are you sure|"
             r"how come|why do you think that|who said that|who told you(?: that)?|"
             r"explain(?: that| your answer)?)"):
        return _event('why')
    if m := match(rf"who is (.+?) ({ROLE})"):
        return _event('kin', actor=_owner(m[1]), role=m[2])
    if m := match(r"who (?:has|holds|is holding|has got) (.+?)(?: (?:right )?now| at the moment)?"):
        return _event('holder', item=_item(m[1]))
    if m := match(rf"(?:does|do) ({PERSON}) (?:still |already )?have (.+?)(?: yet| now| already)?"):
        return _event('has', actor=_actor(m[1]), item=_item(m[2]))
    if m := match(rf"(?:has ({PERSON}) got|is ({PERSON}) holding) (.+?)(?: yet| now| already)?"):
        return _event('has', actor=_actor(m[1] or m[2]), item=_item(m[3]))
    if m := match(r"who (?:is (?:going|supposed|expected|due) to|was supposed to|will|might) (?:get|receive) (.+)"):
        return _event('recipient', item=_item(m[1]))
    if m := match(rf"who is ({PERSON}) (?:giving|handing|passing) (.+) to"):
        return _event('recipient', actor=_actor(m[1]), item=_item(m[2]))
    if m := match(r"who (?:gets|is getting|is receiving) (.+)"):
        return _event('recipient', item=_item(m[1]))
    if m := match(rf"who (?:does ({PERSON}) (?:plan|intend|want) to|"
                  rf"is ({PERSON}) (?:going|planning) to|will ({PERSON})) {TRANSFER} (.+) to"):
        return _event('recipient', actor=_actor(m[1] or m[2] or m[3]), item=_item(m[4]))
    if m := match(rf"(?:did ({PERSON}) (?:actually |already )?{TRANSFER}|"
                  rf"has ({PERSON}) (?:already )?(?:given|handed|passed|delivered)) "
                  rf"(.+?) to ({PERSON})(?: yet)?"):
        return _event('gave_to', actor=_actor(m[1] or m[2]), item=_item(m[3]), target=_person(m[4]))
    if m := match(rf"did ({PERSON}) (?:actually )?(?:follow through|do it|keep (?:his|her|their) promise)"
                  r"(?: (?:on|with) (.+?))?(?: yet)?"):
        item = '' if not m[2] or re.fullmatch(r'(?:the|his|her|their) plan', m[2]) else _item(m[2])
        return _event('done', actor=_actor(m[1]), item=item)
    if match(r"(?:did (?:that|it) happen(?: yet)?|has (?:that|it) happened(?: yet)?|"
             r"did (?:the plan|it) go (?:through|ahead)|was the plan completed)"):
        return _event('done')
    if m := match(r"what (?:happened|became of)(?: to)?(?: (.+))?"):
        return _event('happened', item=_item(m[1]) if m[1] else '')
    if match(r"when(?: exactly| (?:is|was) (?:that|it)(?: (?:supposed|going|due) to happen)?|"
             r" will (?:it|that) happen)?"):
        return _event('when')
    if m := match(rf"when (?:does ({PERSON}) (?:plan|intend) to|is ({PERSON}) going to|"
                  rf"will ({PERSON})) {TRANSFER} (.+)"):
        return _event('when', actor=_actor(m[1] or m[2] or m[3]), item=_item(m[4]))
    return None


def _statement(text):
    status = REPORTED
    if prefix := re.match(r"^(?:i (?:think|believe|guess|suspect)(?: that)?|"
                          r"perhaps|possibly|maybe|probably|apparently) ", text):
        status = TENTATIVE
        text = text[prefix.end():]
    correction = re.match(r"^(?:actually|correction|i meant|i was wrong) ", text)
    if correction:
        text = text[correction.end():]
    if re.match(rf"^{PERSON} (?:probably|possibly|apparently|maybe) ", text):
        status = TENTATIVE
        text = re.sub(r" (?:probably|possibly|apparently|maybe) ", ' ', text, count=1)
    if ' might ' in text or ' may ' in text:
        status = TENTATIVE
        text = re.sub(r" (?:might|may) be ", ' is ', text)
        text = re.sub(r" (?:might|may) have (?:given|handed|passed) ", ' gave ', text)
        text = re.sub(r" (?:might|may) have ", ' has ', text)
        text = re.sub(rf" (?:might|may) ({TRANSFER}) ", r" plans to \1 ", text)
    if m := re.fullmatch(rf"({PERSON}) is ({PERSON}(?: s)?) ({ROLE})", text):
        return _event('correct_relation' if correction else 'relation', status,
                      actor=_owner(m[2]), target=_person(m[1]), role=m[3])
    if m := re.fullmatch(rf"({PERSON}(?: s)?) ({ROLE}) is ({PERSON})", text):
        return _event('correct_relation' if correction else 'relation', status,
                      actor=_owner(m[1]), target=_person(m[3]), role=m[2])
    text = re.sub(rf"^({PERSON}) has (?:just |already )?(?:given|handed|passed|delivered) ", r"\1 gave ", text)
    if m := re.fullmatch(rf"({PERSON}) (?:now |still )?(?:has|holds|is holding) (.+?)(?: (?:right )?now)?", text):
        return _event('hold', status, actor=_actor(m[1]), item=_item(m[2]))

    when = ''
    if moment := TIME.search(text):
        when = moment[1]
        text = text[:moment.start()]
    # A cancellation has no recipient slot, so don't discard a named one.
    if m := re.fullmatch(rf"({PERSON}) (?:cancell?ed|called off|dropped) (?:the|his|her|their|that) plan"
                         r"(?: for (.+))?", text):
        item = m[2]
        return _event('cancel', status, actor=_actor(m[1]), item=_item(item) if item else '')
    if m := re.fullmatch(rf"({PERSON}) (?:({FUTURE} {TRANSFER})|(?:just )?{PAST}) (.+?) to (.+)", text):
        operation = 'plan' if m[2] else ('correct_give' if correction else 'give')
        if operation == 'plan' and when.startswith(('yesterday', 'last ')):
            return _event('retry')
        if operation != 'plan' and when.startswith(('tomorrow', 'next ', 'later')):
            return _event('retry')
        actor = _actor(m[1])
        item = _item(m[3])
        if role := re.fullmatch(rf"(?:his|her|their) ({ROLE})", m[4]):
            return _event(operation, status, actor, item, role=role[1], when=when)
        return _event(operation, status, actor, item, target=_person(m[4]), when=when)
    return _event('retry')


def parse_event(text, options=(), missing_role=False):
    """Return (operation, certainty, actor, item, target, role, time)."""
    if not isinstance(text, str) or not 0 < len(text) <= 280:
        return _event('retry')
    line = text.lower().replace('’', "'").replace('‘', "'").strip()
    question = '?' in line
    line = ' '.join(line.rstrip('?.!').replace(',', ' ').split())
    line = re.sub(r'\bto (morrow|night)\b', r'to\1', line)
    if not re.fullmatch(r"[a-z0-9' -]+", line):
        return _event('retry')
    line = re.sub(r'^(?:(?:please|well|okay|ok|so|hey cogitamus) )+', '', line)
    line = re.sub(r' (?:please|for me)$', '', line)
    line = re.sub(r'^and (?=before that|who |what |when |now$)', '', line)
    if not question and tuple(options) == ('same person', 'different people'):
        if re.fullmatch(r"yes|(?:yes )?(?:they are|they're|theyre|that is|that's|thats|it is) (?:the )?same person", line):
            return _event('choose', target='same person')
        if re.fullmatch(r"no|(?:no )?(?:they are|they're|theyre) different people", line):
            return _event('choose', target='different people')
    if options and not question and (selected := _choice(line, options)):
        return _event('choose', target=selected)
    if (missing_role or options) and not question and re.fullmatch(
            r"unknown|unsure|nope|none|no idea|i (?:do not|don'?t) know|(?:i am |i'?m )?not sure", line):
        return _event('unsure')
    if missing_role and not question and not NEGATIVE.search(line) and line not in (
            'hello', 'help', 'reset', 'thanks', 'yes', 'no', 'why', 'when', 'hi', 'hey'):
        response = re.fullmatch(rf"(?:(i think|maybe|perhaps|probably) )?"
                                rf"(?:(?:it is|it's|her name is|his name is|their name is) )?({PERSON})", line)
        if response:
            try:
                return _event('supply_name', TENTATIVE if response[1] else REPORTED, target=_person(response[2]))
            except ValueError:
                pass
    if line in ('hello', 'hi', 'hey', 'good morning', 'good evening'):
        return _event('hello')
    if line in ('thank you', 'thanks', 'great', 'perfect'):
        return _event('thanks')
    if line in ('help', 'what can you do', 'what can i say', 'who are you'):
        return _event('help')
    if not question and line in ('reset', 'forget everything', 'start over', 'clear your memory'):
        return _event('reset')
    line = re.sub(r"^(who|what|when)'?s ", r"\1 is ", line)
    line = re.sub(r"^([a-z-]+)'s (going to|planning to|holding) ", r"\1 is \2 ", line)
    prompt = re.match(r'^(?:(?:can|could|would) you tell me|do you remember|do you know|remind me|tell me) ', line)
    if NEGATIVE.search(line[prompt.end():] if prompt else line):
        return _event('retry')
    try:
        query = _query(line[prompt.end():] if prompt else line)
        if query:
            return query
        if not (question or prompt):
            return _statement(line)
    except ValueError:
        pass
    return _event('retry')
