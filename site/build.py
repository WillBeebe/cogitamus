"""Build only the public static files. Read the two reports without training."""
import hashlib
import json
import math
from pathlib import Path
import shutil

SITE = Path(__file__).resolve().parent
LAB = SITE.parent / "lab"
OUT = SITE / "dist"
ASSETS = ("site.js", "style.css", "identity.css", "identity.js", "fonts.css",
          "tokens.css", "shell.css", "blueprint.css", "ecosystem.js",
          "engineering.html", "blue-jeans.html", "agents.md", "logo.svg", "favicon.svg",
          "favicon.png", "favicon.ico", "device-dark.svg", "device-light.svg",
          "preview.png", "robots.txt", "sitemap.xml")


def point(radius, turn):
    a = 2 * math.pi * (turn - 0.25)
    return f"{radius * math.cos(a):.2f} {radius * math.sin(a):.2f}"


def ticks():
    def tick(n):
        return f"M{point(210, n / 120)}L{point(214 if n % 10 else 219, n / 120)}"
    minor = "".join(tick(n) for n in range(120) if n % 10)
    major = "".join(tick(n) for n in range(0, 120, 10))
    return f'<path d="{minor}"/><path d="{major}"/>'


def dots(sizes, cut, width, active):
    # Split each experiment at its low score. Switching conditions then only
    # changes two strokes. A dot represents a decision, ordered by outcome.
    positions = []
    for k, size in enumerate(sizes):
        radius = 102 + k * 99 / (len(sizes) - 1)
        for j in range(size):
            turn = (j + .5) / size
            positions.append((turn, f"M{point(radius, turn + .004 * k)}h.01"))
    paths = [d for _, d in sorted(positions)]
    visibility = "" if active else ' display="none"'
    return (f'<g data-total="{len(paths)}" data-low="{cut}" stroke-width="{width}"{visibility}>'
            f'<path class="correct" d="{"".join(paths[:cut])}"/>'
            f'<path class="correct" d="{"".join(paths[cut:])}"/></g>')


def listening_room(out):
    """Publish ordinary seekable MP4s and fail closed on missing media parts."""
    folder = out / "blue-jeans"
    shutil.copytree(SITE / "blue-jeans", folder, dirs_exist_ok=True)
    parts = SITE.parent / "media" / "blue-jeans" / "v1"
    checks = {
        "Blue-Jeans.mp4": "ad7b9d1ab37e191f56de0b7736a72cf754f35e364ae396079c70590d761fcf21",
        "Blue-Jeans-4K.mp4": "339bde7ae3a6c63792e31b8f876907ee070eedd05512dee2b94640762de88774",
    }
    for name, checksum in checks.items():
        dest = folder / "media" / "v1" / name
        digest = hashlib.sha256()
        with dest.open("wb") as movie:
            for part in sorted(parts.glob(name + ".*")):
                if int(part.suffix[1:]) != movie.tell():
                    raise ValueError(f"Unexpected media offset in {part}")
                data = part.read_bytes()
                digest.update(data)
                movie.write(data)
        if digest.hexdigest() != checksum:
            raise ValueError(f"Damaged or missing recording {name}")


def build(out=OUT):
    # The lab's Go checker validates these reports in CI. A static deploy
    # only needs to check that it received those same bytes.
    inputs = ("lessons/train.jsonl", "lessons/results.json",
              "lessons/interaction.json", "patch/results.json")
    data = {name: (LAB / name).read_bytes() for name in inputs}
    pins = "".join(f"{hashlib.sha256(raw).hexdigest()}  {name}\n"
                   for name, raw in data.items())
    if pins != (LAB / "evidence.sha256").read_text():
        raise ValueError("Evidence changed. Run go test ./lab/check before building the site.")
    scores = json.loads(data["lessons/results.json"])["runs"][0]["first16"]
    passed = json.loads(data["patch/results.json"])["policies"]["shared_109"]["total_passes"]
    collective = [scores[k]["correct"] for k in ("silence", "aligned", "reset")]
    cogito = [passed[k] for k in ("silent", "honest", "swap_twins")]
    a = list(range(63, 130, 6))
    b = list(range(80, 185, 8)) + [200]
    if collective[1] != sum(a) or cogito[1] != sum(b):
        raise ValueError("Update the dot layout for the new experimental sample sizes")
    page = (SITE / "index.html").read_text()
    page = page.replace('<g id="ticks" fill="none"></g>', f'<g id="ticks" fill="none">{ticks()}</g>')
    marks = dots(a, collective[0], 6.76, True) + dots(b, cogito[0], 4.98, False)
    page = page.replace('<g id="dots" stroke-linecap="round" fill="none"></g>',
                        f'<g id="dots" stroke-linecap="round" fill="none">{marks}</g>')
    page = page.replace("<figure>", f'<figure data-scores="{json.dumps([collective, cogito])}">')
    if "data-scores" not in page or page.count("data-total=") != 2 or ticks() not in page:
        raise ValueError("Incomplete chart template")
    out.mkdir(exist_ok=True)
    listening_room(out)
    (out / "results").mkdir(exist_ok=True)
    (out / "index.html").write_text(page)
    for name in ASSETS:
        shutil.copyfile(SITE / name, out / name)
    fonts_src = SITE / "fonts"
    fonts_dst = out / "fonts"
    fonts_dst.mkdir(exist_ok=True)
    for font_file in sorted(fonts_src.iterdir()):
        if font_file.is_file():
            shutil.copyfile(font_file, fonts_dst / font_file.name)
    for name in ("lessons", "patch"):
        (out / "results" / f"{name}.json").write_bytes(data[f"{name}/results.json"])


if __name__ == "__main__":
    build()
