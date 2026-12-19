"""Generate only the unlabeled reader log and a single hand-authored stress case."""
import json
import random


def generate():
    rand = random.Random(20261218)
    # One new common bit per row. Readers 2–4 are noisy in the middle.
    rows = []
    healthy = [76, 92, 88, 95, 87, 85]
    for rates in (healthy, [76, 55, 55, 55, 87, 85], healthy):
        for _ in range(96):
            bit = rand.randrange(2)
            rows.append([bit ^ (rand.randrange(100) >= rate) for rate in rates])
    # Identical in every replay. The seal and ink disagree with the notch
    # and watermark. The photo is a copy of the seal, never a seventh reader.
    return dict(slip=[0, 0, 0, 1, 0, 1, 1, 1], rows=rows)


if __name__ == '__main__':
    print(json.dumps(generate(), separators=(',', ':')))
