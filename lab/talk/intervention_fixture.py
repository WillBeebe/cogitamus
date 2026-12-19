"""Precompute potential observations. The relay reads the output, never the generator."""
import json
from random import Random


def bank(responsive=0, decoy=0):
    rng = Random(79999)
    ratings = [76, 92, 88, 95, 87, 85, 86, 84]

    def target():
        bit = rng.randrange(2)
        fault = rng.randrange(100) < 35
        extra = rng.randrange(100) < 50

        def view(knob, level='A'):
            switch = bool(knob and knob == responsive and fault)
            disturb = bool(knob and knob == decoy and level == 'A' and extra)
            return [bit ^ switch ^ disturb ^ (rng.randrange(100) >= p) for p in ratings]
        return view

    screen = []
    for _ in range(24):
        read = target()
        screen.append([read(k) for k in (0, 0, 1, 2, 3, 4)])
    confirmations = [[] for _ in range(4)]
    for _ in range(64):
        read = target()
        defaults = [read(0), read(0)]
        for j, batch in enumerate(confirmations, 1):
            batch.append(defaults+[read(j), read(j, 'B')])

    # Deliberate stress case: a global polarity change reverses every bit,
    # including the duplicated seal. Truth exists only on a separate scorecard.
    base = [1, 0, 0, 1, 0, 0, 0, 0, 1]
    tapes = [base]+[[1-b for b in base] if k in (responsive, decoy) else base
                    for k in range(1, 5)]
    return dict(screen=screen, confirmations=confirmations, tapes=tapes)


def generate():
    # Each index is local to the instrument. The same bank supports both
    # interpretations of what the power change means.
    unchanged = bank()
    worlds = [bank(responsive=3), bank(decoy=2), bank()]
    for world in worlds:
        world['repeats'] = unchanged['screen']
        world['confirmations'].insert(0, unchanged['confirmations'][0])
    return worlds


if __name__ == '__main__':
    print(json.dumps(generate(), separators=(',', ':')))
