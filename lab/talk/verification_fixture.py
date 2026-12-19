"""Construct matched examples using anonymous instrument and reference tapes."""
import json
from random import Random


def fixtures():
    rng = Random(89999)
    families = [0, 1, 3, 2, 2, 0, 1, 3]
    loads = [10, 4, 2, 8, 2, 1, 1, 4]
    original = [1, 0, 1, 0, 1, 1, 0, 0]

    def view(bit):
        row = [bit]*8
        for j in rng.sample(range(8), rng.randrange(3)):
            row[j] ^= 1
        return row

    views = [[view(b), view(b), view(1-b), view(1-b)] for b in original]
    # Two possible case tapes from the power trial. The price of checking
    # is paid for a separate calibration target, never for a case label.
    base = [1, 0, 0, 1, 0, 0, 0, 0, 1]
    sensor = dict(families=families, loads=loads, views=views,
                  tapes=[base, [1-b for b in base]])

    history = []
    for f, count in enumerate([4, 12, 16, 28]):
        for j in range(32):
            bit = rng.randrange(2)
            history.append(dict(family=f, default=bit, reference=bit ^ int(j < count)))
    rng.shuffle(history)
    other = [dict(row, family=5-row['family']) if row['family'] >= 2 else row
             for row in history]
    # Keep the station contrasts and all case observations fixed. In the
    # mirror example a single reference bit at station four changes.
    answers = [1, 1, 0, 1, 0, 1, 0, 1]
    mirror = answers.copy()
    mirror[3] ^= 1
    return dict(sensor=sensor, histories=[history, other], references=[answers, mirror])


if __name__ == '__main__':
    print(json.dumps(fixtures(), separators=(',', ':')))
