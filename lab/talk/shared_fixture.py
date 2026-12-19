"""Unlabeled capture pairs and fixed test readings for the physical replay."""
import json
from random import Random


def capture_log(persistent):
    rand = Random(70000)
    rates = (76, 92, 88, 95, 87, 85, 86, 84)
    pairs = []
    for _ in range(192):
        target = rand.randrange(2)
        flips = [rand.randrange(100) < 35 for _ in range(2)]
        views = []
        for flip in flips:
            views.append([target ^ (flips[0] if persistent else flip and i < 6)
                          ^ (rand.randrange(100) >= accuracy)
                          for i, accuracy in enumerate(rates)])
        pairs.append(views)
    return pairs


def generate():
    # The first two runs are paired counterfactuals. Only policy changes.
    # The third removes both alternative readings. In the fourth they
    # share the same distortion as the slip, even across repeated captures.
    # Run five preserves the original all-Mae slip. In the paired example
    # the notch dissents, so badge and notch also distinguish Ivy from Ella.
    slip = [1, 0, 0, 1, 0, 1, 0]
    unanimous = [1, 0, 0, 1, 0, 0, 0]
    return dict(logs=[capture_log(False), capture_log(True)],
                tapes=[slip+[1, 0], slip+[1, 0], slip+[-1, -1], unanimous+[0, 1], unanimous+[1, 0]])


if __name__ == '__main__':
    print(json.dumps(generate(), separators=(',', ':')))
