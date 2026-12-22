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
        cls.page = Page((cls.out / "index.html").read_text(encoding="utf-8"))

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

    def test_site_links_and_locked_rail(self):
        for url in self.page.urls:
            if url.startswith("/"):
                self.assertTrue((self.out / url[1:]).is_file(), url)
        for name in "fari nexum nectere catena comlink fides fabrica pactum speculum vestigium".split():
            url = f"https://{name}.fyi/"
            self.assertIn(url, self.page.urls)
            self.assertIn(url, (self.out / "agents.md").read_text(encoding="utf-8"))
        for extra in (
            "https://fari.fyi/memoria/",
            "https://eventum.fyi/",
            "https://conspectus.fyi/",
            "./engineering.html",
        ):
            self.assertIn(extra, self.page.urls)

        html_src = (self.out / "index.html").read_text(encoding="utf-8")
        rail_match = re.search(r'<nav[^>]*aria-label="Catena ecosystem"[^>]*>(.*?)</nav>', html_src, re.DOTALL)
        self.assertIsNotNone(rail_match, "missing Catena ecosystem rail")
        rail_links = re.findall(r'<a[^>]*>(?:<span[^>]*></span>)?([^<]+)</a>', rail_match.group(1))
        self.assertEqual(
            [lbl.strip() for lbl in rail_links[:8]],
            ["00 Catena", "04 Nectere", "05 Cogitamus", "03 Fari", "01 Comlink", "02 Nexum", "06 Memoria", "07 Eventum"],
        )

    def test_repeat_navigation(self):
        # A link to the current fragment gets no hashchange event. The browser
        # must be able to scroll there on its own, including from the notes.
        for url in self.page.urls:
            if url.startswith("#"):
                self.assertIn(url[1:], self.page.ids)

    def test_readmes(self):
        for readme in build.SITE.parent.rglob("*.md"):
            for target in re.findall(r'\]\(([^ )]+)\)', readme.read_text(encoding="utf-8")):
                if not target.startswith(("https://", "http://", "#")):
                    self.assertTrue((readme.parent / target.split("#")[0]).exists(), target)

    def test_identity_world_and_assets(self):
        for name in (
            "identity.css", "identity.js", "tokens.css", "shell.css",
            "blueprint.css", "ecosystem.js", "engineering.html",
            "favicon.svg", "favicon.ico", "device-dark.svg", "device-light.svg",
        ):
            target = self.out / name
            self.assertTrue(target.is_file(), name)
            self.assertGreater(target.stat().st_size, 0, name)
        for url in self.page.urls:
            if url.startswith("./") and url != "./":
                target = url[2:].split("#")[0]
                if target:
                    self.assertTrue((self.out / target).is_file(), url)
        self.assertEqual(
            (build.SITE.parent / "assets" / "logo.svg").read_bytes(),
            (self.out / "logo.svg").read_bytes(),
        )
        for css_name in ("identity.css", "style.css"):
            css = (self.out / css_name).read_text(encoding="utf-8")
            self.assertNotRegex(css, r"@import\b|url\(")
        html_src = (self.out / "index.html").read_text(encoding="utf-8")
        self.assertIn('data-world="cogitamus"', html_src)
        self.assertIn('data-cid-mount="cogitamus"', html_src)
        self.assertIn('id="cid-cogitamus-lineup"', html_src)
        self.assertIn('aria-label="Catena ecosystem"', html_src)
        self.assertIn('data-eco-theme-toggle', html_src)

        readme = (build.SITE.parent / "README.md").read_text(encoding="utf-8")
        self.assertNotIn("◉", readme)
        self.assertIn('src="assets/logo.svg"', readme)
        self.assertIn('srcset="assets/stack-dark.svg"', readme)
        self.assertIn('srcset="assets/stack-light.svg"', readme)
        self.assertIn("https://cogitamus.fyi/engineering.html", readme)
        for eco_url in (
            "https://catena.fyi/",
            "https://nectere.fyi/",
            "https://cogitamus.fyi/",
            "https://fari.fyi/",
            "https://comlink.fyi/",
            "https://nexum.fyi/",
            "https://fari.fyi/memoria/",
            "https://eventum.fyi/",
        ):
            self.assertIn(eco_url, readme)

    def test_engineering_blueprints_and_public_links(self):
        eng_src = (self.out / "engineering.html").read_text(encoding="utf-8")
        eng_page = Page(eng_src)
        for asset in ("./tokens.css", "./shell.css", "./blueprint.css", "./style.css", "./ecosystem.js"):
            self.assertIn(asset, eng_page.urls)
        for plate in ("cat-cog-001", "cat-cog-002", "cat-cog-003", "cat-cog-004"):
            self.assertIn(f'data-bp-id="{plate}"', eng_src)
        for url in eng_page.urls:
            if url.startswith("./") and url != "./":
                target = url[2:].split("#")[0]
                if target:
                    self.assertTrue((self.out / target).is_file(), url)
            if url.startswith("#"):
                self.assertIn(url[1:], eng_page.ids)

        eco_src = (self.out / "ecosystem.js").read_text(encoding="utf-8")
        for pub_url in (
            "https://cogitamus.fyi/engineering.html",
            "https://fari.fyi/memoria/engineering.html",
            "https://eventum.fyi/engineering.html",
        ):
            self.assertIn(pub_url, eco_src)

        sitemap = (self.out / "sitemap.xml").read_text(encoding="utf-8")
        self.assertIn("https://cogitamus.fyi/engineering.html", sitemap)

        for fname in ("index.html", "engineering.html", "ecosystem.js", "site.js"):
            txt = (self.out / fname).read_text(encoding="utf-8")
            for forbidden in ("localhost", "127.0.0.1", "../shared/", "memoria.fyi", "topnav-preview", "Mock Review Hub"):
                self.assertNotIn(forbidden, txt, f"{forbidden} found in {fname}")


if __name__ == "__main__":
    unittest.main()
