"""Check the shipped replay against the lab and its public documentation."""
from html.parser import HTMLParser
import json
from pathlib import Path
import re
import tempfile
import unittest

import build


class Page(HTMLParser):
    def __init__(self, source):
        super().__init__()
        self.urls = set()
        self.ids = set()
        self.rings = []
        self.feed(source)

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if "id" in attrs:
            self.ids.add(attrs["id"])
        for key in ("href", "src"):
            if key in attrs:
                self.urls.add(attrs[key])
        if tag == "figure":
            self.scores = json.loads(attrs["data-scores"])
        if tag == "g" and "data-total" in attrs:
            self.rings.append([])
        if tag == "path" and attrs.get("class") == "correct":
            self.rings[-1].append(attrs["d"].count("h.01"))


class SiteTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.out = Path(tmp.name)
        build.build(cls.out)
        cls.page = Page((cls.out / "index.html").read_text())

    def test_decision_counts(self):
        self.assertEqual(self.page.scores, [[384, 1152, 384], [1024, 2048, 0]])
        for ring, scores in zip(self.page.rings, self.page.scores):
            self.assertEqual(sum(ring), scores[1])
            self.assertEqual(ring[0], scores[0])
            self.assertIn(scores[2], [0, ring[0]])
        self.assertEqual(len(self.page.rings), 2)

    def test_original_reports(self):
        for name in ("lessons", "patch"):
            self.assertEqual((self.out / "results" / f"{name}.json").read_bytes(),
                             (build.LAB / name / "results.json").read_bytes())

    def test_site_links(self):
        for url in self.page.urls:
            if url.startswith("/"):
                self.assertTrue((self.out / url[1:]).is_file(), url)
        for name in "fari nexum nectere catena comlink fides fabrica pactum speculum vestigium".split():
            url = f"https://{name}.fyi/"
            self.assertIn(url, self.page.urls)
            self.assertIn(url, (self.out / "agents.md").read_text())
            self.assertIn(url, (build.SITE.parent / "README.md").read_text())

    def test_repeat_navigation(self):
        # A link to the current fragment gets no hashchange event. The browser
        # must be able to scroll there on its own, including from the notes.
        for url in self.page.urls:
            if url.startswith("#"):
                self.assertIn(url[1:], self.page.ids)

    def test_readmes(self):
        for readme in build.SITE.parent.rglob("*.md"):
            for target in re.findall(r'\]\(([^ )]+)\)', readme.read_text()):
                if not target.startswith(("https://", "http://", "#")):
                    self.assertTrue((readme.parent / target.split("#")[0]).exists(), target)

    def test_identity_world_and_assets(self):
        for name in ("identity.css", "identity.js", "favicon.svg", "favicon.ico", "device-dark.svg", "device-light.svg"):
            target = self.out / name
            self.assertTrue(target.is_file(), name)
            self.assertGreater(target.stat().st_size, 0, name)
        for url in self.page.urls:
            if url.startswith("./") and url != "./":
                self.assertTrue((self.out / url[2:]).is_file(), url)
        css = (self.out / "identity.css").read_text(encoding="utf-8")
        self.assertNotRegex(css, r"@import\b|url\(")
        html_src = (self.out / "index.html").read_text(encoding="utf-8")
        self.assertIn('data-world="cogitamus"', html_src)
        self.assertIn('data-cid-mount="cogitamus"', html_src)
        self.assertIn('aria-label="Catena ecosystem"', html_src)
        self.assertIn('data-eco-theme-toggle', html_src)
        readme = (build.SITE.parent / "README.md").read_text(encoding="utf-8")
        self.assertNotIn("◉", readme)
        self.assertIn('src="assets/logo.svg"', readme)
        self.assertIn('srcset="assets/stack-dark.svg"', readme)
        self.assertIn('srcset="assets/stack-light.svg"', readme)


if __name__ == "__main__":
    unittest.main()
