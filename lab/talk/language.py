"""Open-name, source-aware Fari dialogue. The English adapter emits symbols."""
import argparse
import base64
import hashlib
import json
from pathlib import Path
import random
import re
import sys
import uuid

from collective import Peer, learn
from english import canonical, normalize, valid, PRONOUNS, capital, join

ROOT = Path(__file__).resolve().parent
LEARN,CORRECT,WHERE,CHECK,WHY,CHOOSE,WITHDRAW,REPEAT,HELLO,HELP,THANKS,RETRY = range(301,313)
VERIFY=313
CLEAR=314
POSSIBLE,REPORTED = 1,2
PHONETIC = dict(zip('abcdefghijklmnopqrstuvwxyz',
    'alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima mike november oscar papa quebec romeo sierra tango uniform victor whiskey x-ray yankee zulu'.split()))
LETTER = {word:letter for letter,word in PHONETIC.items()}
LETTER.update(alfa='a',juliett='j',whisky='w',xray='x')


def name_tokens(name):
    raw = name.encode('ascii')
    return [len(raw), *raw]


def name(raw, allow_pronoun=False):
    value = canonical(raw.strip())
    if spelled:=re.fullmatch(r'(?:word |name |thing )?(?:spelled|spelt) (.+)',value):
        parts=re.sub(r'\bx ray\b','x-ray',spelled[1]).split()
        if not 2<=len(parts)<=24 or any(part not in LETTER and not re.fullmatch('[a-z]',part) for part in parts):
            raise ValueError('Unclear spelling')
        value=''.join(LETTER.get(part,part) for part in parts)
    if allow_pronoun and value in PRONOUNS:
        return ''
    if not valid(value) or value in PRONOUNS:
        raise ValueError('Unclear name')
    return value


def parse(text, options=()):
    """Map phrases to a bounded set of operations; names have no fixed list."""
    original = text.lower().strip()
    correcting = bool(re.match(r"^(actually|no[,. ]|correction|i was wrong|i meant)", original))
    s = normalize(text)
    match = lambda pattern: re.fullmatch(pattern,s)
    try:
        if options:
            candidate = re.sub(r"^(?:i meant |i mean |it is |the correct one is |it was )", '', s)
            candidate = canonical(candidate)
            candidate = re.sub(r' (?:one|option)$','',candidate)
            if candidate in ('first','second','last') and len(options)>=2:
                return [CHOOSE,*name_tokens(options[{'first':0,'second':1,'last':-1}[candidate]])]
            if candidate in options:
                return [CHOOSE,*name_tokens(candidate)]
        if match(r"(?:hi|hello|hey|good (?:morning|afternoon|evening))(?: cogitamus)?"):
            return [HELLO]
        if match(r"(?:thanks|thank you|great|perfect)(?: very much)?"):
            return [THANKS]
        if match(r"(?:help|what can you (?:do|remember)|who are you)"):
            return [HELP]
        if match(r"(?:why|why is that|how (?:do|did) you know(?: that)?|how come|are you sure(?: about that)?|what makes you (?:say|think) that|explain(?: that| your answer)?)"):
            return [WHY]
        if match(r"(?:repeat(?: that)?|say that again|what did you say)"):
            return [REPEAT]
        if match(r"(?:forget everything|clear (?:your |the )?memory|start (?:over|again)|reset)"):
            return [CLEAR]
        if m:=match(r"(?:ask|asked|check with|verify with) (?:the other mind|the mac|mac|elora)(?: about| regarding) (.+)"):
            return [CHECK,*name_tokens(name(m[1],True))]
        if m:=match(r"(?:tell me |do you (?:know|remember) |remind me )?where (?:can i find |should i look for |(?:did i |i )(?:put|leave|keep|store|place) |(?:is|are) )?(.+?)(?: (?:is|are|located|is located|are located))?"):
            return [WHERE,*name_tokens(name(m[1],True))]
        if m:=match(r"(?:find|locate|look for|help me find|what about|how about) (.+)"):
            return [WHERE,*name_tokens(name(m[1],True))]
        if m:=match(r"(?:is|are) (.+?) (?:really |still )?in (.+)"):
            return [VERIFY,*name_tokens(name(m[1],True)),*name_tokens(name(m[2]))]
        if m:=match(r"(?:i (?:don't|dont|do not|no longer) (?:know|remember) where (?:is |are )?|forget (?:about )?)(.+?)(?: (?:is|are))?"):
            return [WITHDRAW,*name_tokens(name(m[1],True))]
        if '?' in text:
            return [RETRY]
        status = REPORTED
        uncertain_prefix = re.match(r"^(?:(?:i think|i believe|i suspect|i guess|i'm not sure but|i am not sure but|maybe|perhaps|probably|possibly) )",s)
        if uncertain_prefix:
            s=s[uncertain_prefix.end():].removeprefix('that ')
            status=POSSIBLE
        s=re.sub(r'^(?:remember(?: that)?|keep in mind that) ','',s)
        if m:=re.fullmatch(r"(.+?) (?:might be|may be|could be|is probably|are probably|is possibly|are possibly|is maybe|are maybe) in (.+)",s):
            item,place=name(m[1],True),name(m[2])
            status=POSSIBLE
        elif m:=re.fullmatch(r"(?:i (?:just )?(?:left|put|placed|keep|hid|stored|moved|packed)|move|put) (.+?) (?:in|into|to) (.+)",s):
            item,place=name(m[1],True),name(m[2])
        elif m:=re.fullmatch(r"(.+?) (?:is|are|was|were|moved) (?:now )?(?:in|inside|inside of|at) (.+)",s):
            item,place=name(m[1],True),name(m[2])
        elif m:=re.fullmatch(r"in (.+)",s):
            item,place='',name(m[1])
        else:
            return [RETRY]
        return [CORRECT if correcting else LEARN,status,*name_tokens(item),*name_tokens(place)]
    except (ValueError,UnicodeEncodeError):
        return [RETRY]


def edit_distance(a,b):
    previous=list(range(len(b)+1))
    for i,x in enumerate(a,1):
        row=[i]
        for j,y in enumerate(b,1):
            row.append(min(row[-1]+1,previous[j]+1,previous[j-1]+(x!=y)))
        previous=row
    return previous[-1]


def repair_spelling(text):
    """Suggest spellings by matching adjacent words to the finite alphabet."""
    s=normalize(text)
    match=re.search(r'\b(?:spelled|spelt) (.+?)(?= (?:is|are|was|were|might be|may be|could be) (?:in|inside|at) |$)',s)
    if not match:
        return {}
    parts=match[1].split()
    if not 2<=len(parts)<=30:
        return {}
    # Each exact codeword is preferred. A joined split word pays a small
    # penalty. Keep a few lowest-cost paths and never commit a repair silently.
    paths=[[] for _ in range(len(parts)+1)]
    paths[0]=[(0,'')]
    for i,part in enumerate(parts):
        if not paths[i]:
            continue
        for width in (1,2):
            if i+width>len(parts):
                continue
            chunk=''.join(parts[i:i+width]).replace('-','')
            for word,letter in LETTER.items():
                distance=edit_distance(chunk,word.replace('-',''))
                if distance>2:
                    continue
                for cost,prefix in paths[i]:
                    paths[i+width].append((cost+distance*4+width-1,prefix+letter))
            paths[i+width]=sorted(set(paths[i+width]))[:6]
    if not paths[-1]:
        return {}
    best=paths[-1][0][0]
    suggestions={}
    for cost,word in paths[-1]:
        if cost>best or len(word)<2:
            continue
        phrase=s[:match.start()]+'spelled '+' '.join(word)+s[match.end():]
        if parse(phrase)[0]!=RETRY:
            suggestions[word]=phrase
    return dict(list(suggestions.items())[:3])


def label(entity):
    return 'the '+entity


def verb(entity):
    last=entity.split()[-1]
    return 'are' if last.endswith('s') and not last.endswith(('ss','us','is')) else 'is'


def claim_text(item,place):
    return f'{label(item)} {verb(item)} in {label(place)}'


def route(path, possible):
    locations=', in '.join(label(n) for n in path[1:])
    return capital(label(path[0])) + (' may be in ' if possible else ' '+verb(path[0])+' in ') + locations+'.'


def render(answer, author, names):
    state=answer['state']
    claims=answer.get('evidence',[])
    subject=answer.get('subject','')
    path=answer.get('path',[])
    if answer.get('kind')=='why':
        if not claims:
            return 'I have no supporting report for that yet.'
        steps=[]
        for claim in claims:
            source=claim['source']['author']
            who='You' if source==author else names.get(source,'the other mind')
            strength=' suggested that ' if claim['status']==POSSIBLE else ' told me that '
            steps.append(who+strength+claim_text(claim['item'],claim['place'])+'.')
        note={'possible':' At least one link is uncertain, so I cannot be sure.',
              'conflict':' The reports disagree, so I need clarification.',
              'cycle':' These locations form a circular reference.'}.get(state,'')
        return ' '.join(steps)+note
    if state=='recorded':
        return ('I’ll remember that '+claim_text(path[0],path[1])+'.' if claims[0]['status']==REPORTED
                else 'I’ll remember that '+label(path[0])+' may be in '+label(path[1])+'.')
    if state in ('reported','possible'):
        phrase=route(path,state=='possible')
        if query:=answer.get('query_place'):
            if query in path[1:]:
                return ('Possibly. ' if state=='possible' else 'According to the reports, yes. ')+phrase
            return 'I have no report placing it in '+label(query)+'. '+phrase
        return phrase
    if state=='unknown':
        return f'I don’t know where {label(subject)} {verb(subject)} yet. Do you have a clue?'
    if state=='conflict':
        return ('I have conflicting reports about '+label(answer['at'])+'. It may be in '+
                join([label(x) for x in answer['options']],'or')+'. Which is correct?')
    if state=='ambiguous':
        return 'Do you mean '+join([label(x) for x in answer['options']],'or')+'?'
    if state=='phonetic':
        return 'I heard '+label(subject)+'. Did you mean '+join([label(x) for x in answer['options']],'or')+'?'
    if state=='spell-confirm':
        spelled=[', '.join(x.upper()) for x in answer['options']]
        return ('Did you mean '+spelled[0]+'?' if len(spelled)==1
                else 'Which spelling did you mean, '+join(spelled,'or')+'?')
    if state=='cycle':
        return 'Those locations point back to each other. Could you correct one of them?'
    if state=='withdrawn':
        return 'I’ve withdrawn my own report about '+label(subject)+'.'
    if state=='cleared':
        return 'I’ve cleared my memory. We can start fresh.'
    return {'need-subject':'Which object are you asking about?',
            'no-answer':'Ask me a question first and I can explain my answer.',
            'hello':'Hello. Tell me what you know, even if you are unsure.',
            'help':'I can track locations, ask another mind, explain my sources and ask you to clarify uncertainty.',
            'thanks':'You’re welcome.',
            'retry':'I didn’t understand that. Could you say it another way?'}[state]


class LanguagePeer(Peer):
    def __init__(self, label):
        super().__init__(label,'--language-peer')
        self.options=[]
        self.phonetic=False
        self.spellings={}

    @staticmethod
    def near(a,b):
        # One insertion, deletion or substitution in the phoneme sequence.
        if len(a)>len(b): a,b=b,a
        if len(b)-len(a)>1: return False
        if len(a)==len(b): return sum(x!=y for x,y in zip(a,b))<=1
        for i in range(len(a)+1):
            if a==b[:i]+b[i+1:]: return True
        return False

    def talk(self, text, names, pronunciation=None):
        confirmed_text=None
        if self.spellings:
            choice=canonical(normalize(text))
            choice=re.sub(r'^(?:i meant |i mean )','',choice)
            choice=canonical(re.sub(r' (?:one|option)$','',choice))
            options=list(self.spellings)
            if choice in ('yes','yes that is right','correct','that is right','first') and len(options)==1:
                choice=options[0]
            elif choice in ('first','second','last') and len(options)>1:
                choice=options[{'first':0,'second':1,'last':-1}[choice]]
            if choice in self.spellings:
                confirmed_text=self.spellings[choice]
                text_for_parse=confirmed_text
            else:
                text_for_parse=text
            self.spellings={}
            self.options=[]
        else:
            text_for_parse=text
        tokens=parse(text_for_parse,self.options)
        if tokens[0]==RETRY and pronunciation:
            self.spellings=repair_spelling(text)
            if self.spellings:
                self.options=list(self.spellings)
                self.phonetic=False
                answer=dict(state='spell-confirm',options=self.options,requestable=False)
                return dict(mind=self.name,heard=text,tokens=tokens,answer=answer,evidence=[],
                            requestable=False,reply=render(answer,self.author,names))
        chosen=bool(self.phonetic and tokens[0]==CHOOSE)
        if chosen:
            tokens[0]=WHERE
        result=self.local(tokens)
        answer=result['answer']
        genuinely_unknown=(answer['state']=='unknown' and tokens[0]==WHERE
                           and answer['subject'] not in result.get('known',[]))
        if pronunciation and genuinely_unknown and not chosen:
            heard=answer['subject']
            phones=pronunciation(heard)
            if len(phones)>=3:
                options=[n for n in result.get('known',[]) if
                         self.near(phones,pronunciation(n)) or
                         edit_distance(heard.replace(' ',''),n.replace(' ',''))<=1]
                if 1<=len(options)<=3:
                    answer=dict(state='phonetic',subject=heard,options=[*options,heard],requestable=False)
                    self.phonetic=True
        if answer['state']!='retry':
            self.options=answer.get('options',[]) if answer['state'] in ('ambiguous','conflict','phonetic') else []
            self.phonetic=answer['state']=='phonetic'
        row=dict(mind=self.name,heard=text,tokens=tokens,answer=answer,
                    evidence=answer.get('evidence',[]),requestable=answer['requestable'],
                    reply=render(answer,self.author,names))
        if confirmed_text:
            row['confirmed_text']=confirmed_text
        return row


def connect(a,b):
    call=uuid.uuid4().hex
    pins=[a.public,b.public]
    for p in (a,b): p.command('join',call=call,peers=pins)
    return dict(call=call,pins=pins)


def typed_trials():
    """Fresh processes and names in every world, plus uncertainty controls."""
    rng=random.Random(263)
    adjectives=['brass','jade','violet','silver','cerulean','linen','copper','crimson']
    nouns=['astrolabe','pendant','spindle','compass','sextant']
    worlds=[(a+' '+n, 'woven pouch '+str(i), 'workroom '+str(i), 'alcove '+str(i))
            for i,(a,n) in enumerate((a,n) for a in adjectives for n in nouns)]
    rng.shuffle(worlds)
    traces=[]
    for item,bag,room,alt in worlds:
        with LanguagePeer('A') as a,LanguagePeer('B') as b:
            connect(a,b)
            names={a.author:a.name,b.author:b.name}
            def say(p,text): return p.talk(text,names)['answer']
            assert say(a,f'I think the {item} is in the {bag}')['state']=='recorded'
            assert say(b,f'The {bag} is in the {room}')['state']=='recorded'
            assert say(b,f'Where is the {item}?')['state']=='unknown'
            transfer=learn(b,a,controls=True)
            answer=say(b,'Where is it?')
            assert answer['state']=='possible' and answer['path']==[item,bag,room]
            why=say(b,'Are you sure?')
            assert why['kind']=='why' and why['evidence'][0]['status']==POSSIBLE
            assert why['evidence'][0]['source']['frame']==transfer['response']['id']
            assert say(b,f'The {item} is in the {alt}')['state']=='conflict'
            assert say(b,'How do you know?')['state']=='conflict'
            assert say(b,f'The {bag}')['state']=='reported'
            assert say(b,'Where is it?')['path']==[item,bag,room]
            assert say(b,f'Is it really in the {room}?')['query_place']==room
            assert say(b,f'The {item} is not in the {bag}')['state']=='retry'
            assert say(b,'Where is it?')['path']==[item,bag,room]
            assert say(a,f'Actually the {item} is in the {alt}')['state']=='recorded'
            say(b,f'Ask the other mind about the {item}')
            learn(b,a)
            conflict=say(b,'Where is it?')
            assert conflict['state']=='conflict' and set(conflict['options'])=={bag,alt}
            assert say(a,f'I don’t know where the {item} is')['state']=='withdrawn'
            say(b,f'Ask the other mind about the {item}')
            learn(b,a)
            assert say(b,'Where is it?')['path']==[item,bag,room]
            a.close()
            assert say(b,'Where is it?')['state']=='reported'
            traces.append(dict(item=item, path=[item,bag,room], alternative=alt))
    # Distinct names with a common suffix must require an explicit choice.
    with LanguagePeer('A') as p:
        names={p.author:'A'}
        for text in ('The blue satchel is in the attic','The red satchel is in the lobby'):
            assert p.talk(text,names)['answer']['state']=='recorded'
        assert p.talk('Where is the satchel?',names)['answer']['state']=='ambiguous'
        assert p.talk('The red satchel',names)['answer']['path']==['red satchel','lobby']
        p.talk('The lobby is in the red satchel',names)
        assert p.talk('Where is the red satchel?',names)['answer']['state']=='cycle'
        assert p.talk('The thing spelled z o r v e x is in the oak box',names)['answer']['state']=='recorded'
        assert p.talk('Where is zorvex?',names)['answer']['path']==['zorvex','oak box']
        assert p.talk('Where is the thing spelled zulu oscar romeo victor echo x ray?',names)['answer']['path']==['zorvex','oak box']
        test_pronunciation=lambda n: {'zorvex':'zorveks','zor vex':'zorveks'}.get(n,'unrelated')
        clarification=p.talk('Where is the zor vex?',names,test_pronunciation)
        assert clarification['answer']['state']=='phonetic' and not clarification['requestable']
        assert p.talk('Zorvex',names,test_pronunciation)['answer']['path']==['zorvex','oak box']
        assert p.talk('Forget everything',names)['answer']['state']=='cleared'
        assert p.talk('Where is zorvex?',names)['answer']['state']=='unknown'
        repaired=p.talk('The thing spelled zulu oscar romeo victor ecco x ray is in the oak box',names,test_pronunciation)
        assert repaired['answer']['state']=='spell-confirm' and 'zorvex' in repaired['answer']['options']
        confirmed=p.talk('Yes',names,test_pronunciation)
        assert confirmed['answer']['path']==['zorvex','oak box'] and 'confirmed_text' in confirmed
    return dict(worlds=len(traces),unknown_before=len(traces),uncertainty_preserved=len(traces),
                conflicts_surfaced=len(traces),clarifications_resolved=len(traces),
                changed_reports_reopened_conflict=len(traces),remote_retractions_honored=len(traces),
                independently_answered_after_disconnect=len(traces),
                modified_and_replayed_packets_rejected=3*len(traces),
                ambiguity_cases=1,cycles_abstained=1,spelled_name_grounded=1,
                phonetic_clarifications=1,trials=traces)


def interactive():
    with LanguagePeer('Cogitamus') as peer:
        while True:
            try: text=input('You › ').strip()
            except (EOFError,KeyboardInterrupt): break
            if text=='/quit': break
            if text:
                print('Cogitamus ›',peer.talk(text,{peer.author:peer.name})['reply'])


def device_demo(args):
    """Exercise novel labels and explicit uncertainty on two actual machines."""
    import wave
    import numpy as np
    from device import Circuit,decode,report_row
    from dialogue import samples

    args.language=True
    with Circuit(args) as circuit:
        a,b=circuit.a,circuit.b
        turns,transfers,track=[],[],[]
        def fixture(p,text):
            return decode(p.command('fixture',text=text)['wav'])
        def utter(p,text,clip=None,record=True):
            if clip is None:
                clip=fixture(p,text)
            row=circuit.turn(p.name,clip)
            if record:
                print(f'{p.name}: {row["heard"]} → {row["reply"]}',flush=True)
                turns.append(dict(report_row(row),intended=text))
                for audio in (clip,base64.b64decode(row['voice'])):
                    rate,data=samples(audio)
                    assert rate==24000
                    track.extend([data,np.zeros(rate//3,dtype='<i2')])
            return row
        item,bag,room,alt='brass compass','velvet pouch','garden shed','kitchen cupboard'
        assert utter(a,f'I think the {item} is in the {bag}.')['answer']['state']=='recorded'
        assert utter(b,f'The {bag} is in the {room}.')['answer']['state']=='recorded'
        question=f'Where is the {item}?'
        clip=fixture(b,question)
        before=utter(b,question,clip)
        assert before['answer']['state']=='unknown'
        transfers.append(learn(b,a,controls=True))
        after=utter(b,question,clip)
        assert after['answer']['state']=='possible' and after['answer']['path']==[item,bag,room]
        assert before['input_sha256']==after['input_sha256']
        assert utter(b,'Are you sure?')['answer']['kind']=='why'
        assert utter(b,f'The {item} is in the {alt}.')['answer']['state']=='conflict'
        assert utter(b,'How do you know?')['answer']['state']=='conflict'
        assert utter(b,f'The {bag}.')['answer']['path']==[item,bag,room]
        assert utter(a,f'Actually the {item} is in the {alt}.')['answer']['state']=='recorded'
        check=f'Ask the other mind about the {item}.'
        assert utter(b,check)['requestable']
        transfers.append(learn(b,a))
        assert utter(b,check)['answer']['state']=='conflict'
        assert utter(b,f'The {alt}.')['answer']['path']==[item,alt]
        a.close()
        assert a.process.poll() is not None
        offline=utter(b,'Where is it?')
        assert offline['answer']['state']=='reported' and offline['answer']['path']==[item,alt]
        assert utter(b,f'Is it really in the {alt}?')['answer']['query_place']==alt
        assert utter(b,'How do you know?')['answer']['kind']=='why'
        # Separate stress panel measures the speech boundary on literal new
        # names, including invented words. No spelling hints or retries.
        panel=[]
        names=['juniper keepsake','cerulean notebook','obsidian talisman','brass sextant',
               'opal inkwell','saffron spool','glimlock','zorvex','quindle','nuvarek','flarnix','tessavon']
        for unfamiliar in names:
            prompt=f'Where is the {unfamiliar}?'
            row=utter(b,prompt,record=False)
            panel.append(dict(name=unfamiliar, heard=row['heard'],
                              exact_symbols=row['tokens']==parse(prompt),
                              state=row['answer']['state']))
        report=dict(devices=[a.info,b.info],circuit=dict(call=circuit.call,pins=circuit.pins),
                    transfers=transfers,teacher_stopped=True,question_sha256=hashlib.sha256(clip).hexdigest(),
                    turns=turns,lexical_panel=panel)
        args.output.mkdir(parents=True,exist_ok=False)
        (args.output/'trace.json').write_text(json.dumps(report,indent=2)+'\n')
        (args.output/'question.wav').write_bytes(clip)
        with wave.open(str(args.output/'conversation.wav'),'wb') as f:
            f.setparams((1,2,24000,0,'NONE','not compressed'))
            f.writeframes(np.concatenate(track).tobytes())
        print('Literal-name speech matches:',sum(x['exact_symbols'] for x in panel),'/',len(panel),flush=True)
        print('Speech panel:',json.dumps(panel),flush=True)


def spelling_demo(args):
    """Test a conventional spoken-letter fallback against opaque names."""
    import wave
    import numpy as np
    from device import Circuit, decode, report_row
    from dialogue import samples

    args.language=True

    def spelled(word):
        return 'the thing spelled '+' '.join(PHONETIC[c] for c in word)

    with Circuit(args) as circuit:
        a,b=circuit.a,circuit.b
        panel,turns,transfers,track=[],[],[],[]
        def utter(p,text,clip=None,record=True):
            if clip is None:
                clip=decode(p.command('fixture',text=text)['wav'])
            row=circuit.turn(p.name,clip)
            if record:
                print(f'{p.name}: {row["heard"]} → {row["reply"]}',flush=True)
                turns.append(dict(report_row(row),intended=text))
                for audio in (clip,base64.b64decode(row['voice'])):
                    rate,data=samples(audio)
                    assert rate==24000
                    track.extend([data,np.zeros(rate//3,dtype='<i2')])
            return row
        def confirm(p,row,expected,record=True):
            options=row['answer'].get('options',[])
            if row['answer']['state']=='spell-confirm' and expected in options:
                rank=options.index(expected)
                response='Yes.' if len(options)==1 else ('First.','Second.','Last.')[rank]
                return utter(p,response,record=record)
            return row
        names=['glimlock','zorvex','quindle','nuvarek','flarnix','tessavon']
        holdout=['vexrin','marnak','oulven','zirpold','krelvix','sylmora'] if args.holdout else []
        for n in [*names,*holdout]:
            phrase=f'Where is {spelled(n)}?'
            row=utter(b,phrase,record=False)
            resolved=confirm(b,row,n,record=False)
            panel.append(dict(name=n, split='holdout' if n in holdout else 'development',
                              heard=row['heard'], exact_symbols=row['tokens']==parse(phrase),
                              candidates=row['answer'].get('options',[]),
                              confirmed_symbols=resolved['tokens']==parse(phrase),
                              state=resolved['answer']['state']))
        item='zorvex'
        # This target failed direct speech in the earlier panel. Retain the
        # result even if the conventional spelling fallback fails.
        first=confirm(a,utter(a,f'{spelled(item)} is in the blue satchel.'),item)
        local=utter(b,'The blue satchel is in the office.')
        query=f'Where is {spelled(item)}?'
        sample=decode(b.command('fixture',text=query)['wav'])
        before=confirm(b,utter(b,query,sample),item)
        success=False
        if (first['answer']['state']=='recorded' and first['answer']['path']==[item,'blue satchel']
                and local['answer']['state']=='recorded' and before['answer']['state']=='unknown'
                and before['answer']['subject']==item):
            transfers.append(learn(b,a,controls=True))
            a.close()
            after=confirm(b,utter(b,query,sample),item)
            success=after['answer']['state']=='reported' and after['answer']['path']==[item,'blue satchel','office']
            if success:
                utter(b,'How do you know?')
                direct=utter(b,'Where is Zorvex?')
                if direct['answer']['state']=='phonetic' and item in direct['answer']['options']:
                    utter(b,'First.' if direct['answer']['options'][0]==item else 'Zorvex.')
        report=dict(devices=[a.info,b.info],circuit=dict(call=circuit.call,pins=circuit.pins),
                    transfers=transfers,turns=turns,spelling_panel=panel,
                    target=item,grounded_and_shared=success)
        args.output.mkdir(parents=True,exist_ok=False)
        (args.output/'trace.json').write_text(json.dumps(report,indent=2)+'\n')
        with wave.open(str(args.output/'conversation.wav'),'wb') as f:
            f.setparams((1,2,24000,0,'NONE','not compressed'))
            f.writeframes(np.concatenate(track).tobytes())
        print('Spoken spelling matches:',sum(x['exact_symbols'] for x in panel),'/',len(panel),flush=True)
        print('After explicit confirmation:',sum(x['confirmed_symbols'] for x in panel),'/',len(panel),flush=True)
        print('Spelling panel:',json.dumps(panel),flush=True)
        print('Grounded and shared Zorvex:',success,flush=True)


if __name__=='__main__':
    if sys.argv[1:]==['check']:
        print(json.dumps(typed_trials(),indent=2))
    elif sys.argv[1:]==['interactive']:
        interactive()
    else:
        parser=argparse.ArgumentParser()
        parser.add_argument('mode',choices=['demo','spell'])
        parser.add_argument('--target',required=True)
        parser.add_argument('--host-key-alias')
        parser.add_argument('--remote-root',required=True)
        parser.add_argument('--output',required=True,type=Path)
        parser.add_argument('--holdout',action='store_true')
        args=parser.parse_args()
        if args.mode=='spell':
            spelling_demo(args)
        else:
            device_demo(args)
