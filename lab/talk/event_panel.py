"""Separate synthetic speech and parsing from the two-device evidence."""
import json
from dialogue import input_pcm
from event_english import parse_event
from speech import Speech

# Expected slots written before running the speech panel. Include commands,
# questions and utterances that should leave memory alone.
CASES = [
    ("Grace is Henry's colleague.", 'relation', 2, 'henry', '', 'grace', 'colleague', ''),
    ("I think Noah is Ava's friend.", 'relation', 1, 'ava', '', 'noah', 'friend', ''),
    ("Evan is holding the red notebook.", 'hold', 2, 'evan', 'red notebook', '', '', ''),
    ("Zoe plans to hand the map to her cousin on Friday.", 'plan', 2, 'zoe', 'map', '', 'cousin', 'friday'),
    ("Oscar might give the violin to Iris.", 'plan', 1, 'oscar', 'violin', 'iris', '', ''),
    ("I think Victor passed the key to Emma.", 'give', 1, 'victor', 'key', 'emma', '', ''),
    ("Daniel handed the blue scarf to Rosa.", 'give', 2, 'daniel', 'blue scarf', 'rosa', '', ''),
    ("Olivia cancelled her plan for the painting.", 'cancel', 2, 'olivia', 'painting', '', '', ''),
    ("Who is going to receive the map?", 'recipient', 2, '', 'map', '', '', ''),
    ("Could you tell me who has the red notebook?", 'holder', 2, '', 'red notebook', '', '', ''),
    ("Did Daniel actually give the scarf to Rosa?", 'gave_to', 2, 'daniel', 'scarf', 'rosa', '', ''),
    ("Who had the violin before that?", 'previous', 2, '', 'violin', '', '', ''),
    ("When is it supposed to happen?", 'when', 2, '', '', '', '', ''),
    ("What makes you say that?", 'why', 2, '', '', '', '', ''),
    ("What if Oscar gave the violin to Iris?", 'retry', 2, '', '', '', '', ''),
    ("Emma never handed the key to Victor.", 'retry', 2, '', '', '', '', ''),
    ("Daniel didn't give Rosa the scarf.", 'retry', 2, '', '', '', '', ''),
    ("I wonder who might like the painting.", 'retry', 2, '', '', '', '', ''),
]


def run():
    engine = Speech()
    rows = []
    mutations = {'relation', 'hold', 'plan', 'give', 'cancel', 'reset', 'correct_relation', 'correct_give'}
    for voice in ('af_heart', 'am_michael'):
        for phrase, *expected in CASES:
            heard = engine.listen(input_pcm(engine.say(phrase, voice)))
            result = parse_event(heard)
            rows.append(dict(voice=voice, phrase=phrase, heard=heard, expected=expected, parsed=result,
                             typed_match=list(parse_event(phrase)) == expected,
                             exact=list(result) == expected,
                             wrong_write=result[0] in mutations and list(result) != expected))
    summary = dict(synthetic_turns=len(rows), typed_correct=sum(row['typed_match'] for row in rows),
                   speech_correct=sum(row['exact'] for row in rows),
                   incorrect_writes=sum(row['wrong_write'] for row in rows),
                   unrecognized=sum(not row['exact'] and row['parsed'][0] == 'retry' for row in rows))
    print(json.dumps(dict(summary=summary, trials=rows), indent=2))


if __name__ == '__main__':
    run()
