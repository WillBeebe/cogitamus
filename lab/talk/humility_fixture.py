"""Expand the two held-out shifts into binary reader views for the Fari replay.

Read the old learner's archived replies from the benchmark. No family rates,
better-side labels or delivery answers are part of this file.
"""
import json
from random import Random
import sys


def instrument(stations, rng):
    def view(bit):
        row = [bit]*8
        for i in rng.sample(range(8), rng.randrange(3)):
            row[i] ^= 1
        return row

    views = []
    for s in stations:
        bit = s['default']
        views.append([view(bit), view(bit), view(1-bit), view(1-bit)])
    # Illustrative downstream case, separate from the benchmark's disputes.
    base = [1, 0, 0, 1, 0, 0, 0, 0, 1]
    return dict(families=[s['family'] for s in stations], loads=[s['load'] for s in stations],
                views=views, tapes=[base, [1-b for b in base]])


def generate(archive):
    rng = Random(91999)
    next_shift = archive['next']
    shifts = [dict(sensor=instrument(x['batch'], rng), answers=x['answers'])
              for x in (archive, next_shift)]
    # Construct a cost control. Families A, B and D give unanimous replies.
    # One earlier C receipt dissents. C can change a decision immediately.
    other = [[dict(r) for r in row] for row in archive['past']]
    first_c = next(r for row in other for r in row if r['family'] == 2)
    first_c['reference'] ^= 1
    stress = [dict(family=family, load=load, default=bit) for family, load, bit in
              [(1, 10, 0), (1, 8, 1), (2, 4, 0), (0, 1, 1),
               (2, 2, 1), (3, 4, 0), (0, 2, 0), (3, 1, 1)]]
    shifts.append(dict(sensor=instrument(stress, rng), answers=[1, 0, 1, 1, 1, 1, 0, 0]))
    return dict(past=archive['past'], other=other, shifts=shifts)


if __name__ == '__main__':
    print(json.dumps(generate(json.load(sys.stdin)), separators=(',', ':')))
