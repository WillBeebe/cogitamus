"""Check the reported results using only Python's standard library."""
import argparse
import json
from pathlib import Path

SEEDS = [109, 263, 587]


def expect(label, actual, expected):
    if actual != expected:
        raise ValueError(f"{label}: expected {expected}, got {actual}")


def check_score(label, score, correct, total):
    expect(label, score, {"correct": correct, "total": total, "rate": round(correct / total, 6)})


def check_lessons(folder):
    training = [json.loads(line) for line in (folder / "train.jsonl").read_text().splitlines()]
    report = json.loads((folder / "results.json").read_text())
    expect("training seeds", [row["seed"] for row in training], SEEDS)
    expect("listener seeds", [run["listener"] for run in report["runs"]], SEEDS)
    expect("world counts", (report["train_worlds"], report["test_worlds"]), (360, 72))
    expect("signed deliveries", report["all_teacher_frames_verified"], True)
    expect("frozen models", report["all_frozen"], True)
    for run, row in zip(report["runs"], training):
        seed = row["seed"]
        expect("parameter counts", row["parameters"], [678, 678, 2459])
        expect("initial weights", run["hash_before"], row["weights"])
        expect("final weights", run["hash_after"], row["weights"])
        expect("fixed examples", run["selector_pairs_matching_fixed"], 72)
        scores = run["first16"]
        for name, correct in {"silence": 384, "aligned": 1152, "reset": 384,
                              "shuffled": 397, "fixed_teacher": 1152, "fixed_rule": 1152}.items():
            check_score(f"listener {seed} {name}", scores[name], correct, 1152)
        check_score(f"listener {seed} full grid", run["all49"]["aligned"], 3528, 3528)

    # Work out the first episode independently from the two changes in route.
    example = report["first_episode"]
    expect("four observations", example["lessons"], [[1, 0, 0], [2, 0, 1], [0, 6, 0], [0, 7, 1]])
    queries = report["sampled_queries"]
    expect("sample size", len(queries), 16)
    expect("distinct queries", len(set(map(tuple, queries))), 16)
    answers = [int(x >= 2) + int(y >= 7) for x, y in queries]
    expect("reference routes", example["correct"], answers)
    expect("predicted routes", example["answers"], answers)
    print("Cogitamus · 384 → 1,152 → 384 correct out of 1,152 per seed. Fixed rule 1,152.")


def check_probe(folder):
    report = json.loads((folder / "interaction.json").read_text())
    expect("decoder seeds", [run["seed"] for run in report["models"]], SEEDS)
    expect("frozen decoders", report["frozen"], True)
    expect("decoder size", report["parameters_added"], 963)
    for run in report["models"]:
        for name, correct in {"four_only": 600, "one_answer": 1800, "other_answer": 0, "exact": 1800}.items():
            check_score(name, run[name]["both"], correct, 1800)
            check_score(name, run[name]["other"], 8568, 8568)
            check_score(name, run[name]["all"], 8568 + correct, 10368)
    print("Follow-up · 600 → 1,800 correct on 1,800 ambiguous cases with a fixed probe.")


def check_patch(folder):
    report = json.loads((folder / "results.json").read_text())
    expect("patch seeds", report["seeds"], SEEDS)
    for name in ["coverage", *(f"shared_{seed}" for seed in SEEDS)]:
        policy = report["policies"][name]
        expect(name, policy["parameters"], 0 if name == "coverage" else 25)
        expect(name, policy["total_passes"],
               {"honest": 2048, "silent": 1024, "swap_twins": 0, "shuffle": 1010})
        expect(name, policy["masked_cue_passes_out_of_4096"], 3072)
    print("Cogito · 2,048 passes per seed, zero with exchanged answers. Fixed rule 2,048.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", nargs="?", type=Path, default=Path(__file__).resolve().parent)
    lab = parser.parse_args().folder
    check_lessons(lab / "lessons")
    check_probe(lab / "lessons")
    check_patch(lab / "patch")
