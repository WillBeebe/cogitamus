"""Check the shipped replay against the lab and its public documentation."""
from html.parser import HTMLParser
import json
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

import build


class Page(HTMLParser):
    def __init__(self, source):
        super().__init__()
        self.urls = set()
        self.ids = set()
        self.rings = []
        self.scores = None
        self.inline_styles = []
        self.feed(source)

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if "style" in attrs:
            self.inline_styles.append((tag, attrs.get("id", "")))
        if tag == "style":
            self.inline_styles.append(("style-tag", ""))
        if "id" in attrs:
            self.ids.add(attrs["id"])
        for key in ("href", "src"):
            if key in attrs:
                self.urls.add(attrs[key])
        if tag == "figure" and "data-scores" in attrs:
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

    def test_listening_room(self):
        self.assertIn("./blue-jeans.html", self.page.urls)
        room = Page((self.out / "blue-jeans.html").read_text(encoding="utf-8"))
        self.assertFalse(room.inline_styles)
        for url in room.urls:
            if url.startswith("./"):
                self.assertTrue((self.out / url).exists(), url)
        for name in ("original.flac", "restored.flac", "cover.jpg", "peaks.json"):
            self.assertTrue((self.out / "blue-jeans/media/v1" / name).stat().st_size)
        for name in ("mic.js", "worklet.js", "core.js"):
            self.assertTrue((self.out / "blue-jeans/stream" / name).is_file())
        for name in ("original", "restored", "mic", "player", "file", "audioOnly"):
            self.assertIn(name, room.ids)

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
        rail_links = re.findall(r'<a[^>]*>([^<]+)</a>', rail_match.group(1))
        self.assertEqual(
            [lbl.strip() for lbl in rail_links[:8]],
            ["Cogitamus", "Catena", "Nectere", "Fari", "Comlink", "Nexum", "Memoria", "Eventum"],
        )

    def test_repeat_navigation(self):
        # A link to the current fragment gets no hashchange event. The browser
        # must be able to scroll there on its own, including from the notes.
        for url in self.page.urls:
            if url.startswith("#"):
                self.assertIn(url[1:], self.page.ids)
        for required_anchor in ("loop", "cogito", "collective", "workbench", "fleet", "labs", "notes"):
            self.assertIn(required_anchor, self.page.ids)

    def test_readmes(self):
        for readme in build.SITE.parent.rglob("*.md"):
            for target in re.findall(r'\]\(([^ )]+)\)', readme.read_text(encoding="utf-8")):
                if not target.startswith(("https://", "http://", "#")):
                    self.assertTrue((readme.parent / target.split("#")[0]).exists(), target)

    def test_identity_fonts_csp_and_assets(self):
        for name in (
            "fonts.css", "identity.css", "identity.js", "tokens.css", "shell.css",
            "blueprint.css", "ecosystem.js", "style.css", "site.js",
            "engineering.html", "favicon.svg", "favicon.ico",
            "device-dark.svg", "device-light.svg",
        ):
            target = self.out / name
            self.assertTrue(target.is_file(), name)
            self.assertGreater(target.stat().st_size, 0, name)

        for font_asset in (
            "fonts/caprasimo.woff2",
            "fonts/caprasimo-OFL.txt",
            "fonts/instrument-sans.woff2",
            "fonts/instrument-sans-OFL.txt",
            "fonts/ibm-plex-mono-400.woff2",
            "fonts/ibm-plex-mono-500.woff2",
            "fonts/ibm-plex-mono-600.woff2",
            "fonts/ibm-plex-mono-OFL.txt",
        ):
            target = self.out / font_asset
            self.assertTrue(target.is_file(), font_asset)
            self.assertGreater(target.stat().st_size, 0, font_asset)

        fonts_css = (self.out / "fonts.css").read_text(encoding="utf-8")
        for font_ref in re.findall(r'url\("([^"]+)"\)', fonts_css):
            self.assertTrue((self.out / font_ref).is_file(), font_ref)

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

        self.assertEqual(self.page.inline_styles, [], "index.html must not contain inline styles")
        vercel = json.loads((build.SITE.parent / "vercel.json").read_text(encoding="utf-8"))
        csp = next(
            h["value"]
            for rule in vercel["headers"]
            for h in rule["headers"]
            if h["key"] == "Content-Security-Policy"
        )
        self.assertIn("style-src 'self'", csp)
        self.assertIn("font-src 'self'", csp)

        html_src = (self.out / "index.html").read_text(encoding="utf-8")
        self.assertIn('data-project="cogitamus"', html_src)
        self.assertIn('data-page="index"', html_src)
        self.assertIn('data-cid-mount="cogitamus"', html_src)
        self.assertIn('aria-label="Catena ecosystem"', html_src)
        self.assertNotIn("data-eco-theme-toggle", html_src)

        readme = (build.SITE.parent / "README.md").read_text(encoding="utf-8")
        self.assertNotIn("◉", readme)
        self.assertNotIn('src="assets/logo.svg"', readme)
        self.assertIn('srcset="assets/stack-dark.svg"', readme)
        self.assertIn('srcset="assets/stack-light.svg"', readme)
        self.assertIn("https://cogitamus.fyi/engineering.html", readme)
        self.assertIn("https://cogitamus.fyi/engineering.html#loop", readme)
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
        self.assertEqual(eng_page.inline_styles, [], "engineering.html must not contain inline styles")
        for asset in ("./fonts.css", "./tokens.css", "./shell.css", "./blueprint.css", "./identity.css", "./ecosystem.js"):
            self.assertIn(asset, eng_page.urls)
        self.assertNotIn("./style.css", eng_page.urls)
        for plate in ("cat-cog-001", "cat-cog-002", "cat-cog-003", "cat-cog-004"):
            self.assertIn(f'data-bp-id="{plate}"', eng_src)
        self.assertIn("loop", eng_page.ids)
        for url in eng_page.urls:
            if url.startswith("./") and url != "./":
                target = url[2:].split("#")[0]
                if target:
                    self.assertTrue((self.out / target).is_file(), url)
            if url.startswith("#"):
                self.assertIn(url[1:], eng_page.ids)

        sitemap = (self.out / "sitemap.xml").read_text(encoding="utf-8")
        self.assertIn("https://cogitamus.fyi/engineering.html", sitemap)

        for fname in ("index.html", "engineering.html", "ecosystem.js", "site.js"):
            txt = (self.out / fname).read_text(encoding="utf-8")
            for forbidden in ("localhost", "127.0.0.1", "../shared/", "memoria.fyi", "topnav-preview", "Mock Review Hub"):
                self.assertNotIn(forbidden, txt, f"{forbidden} found in {fname}")

    def test_style_fari_matches_style_css_if_faric_available(self):
        faric = shutil.which("faric") or str(Path.home() / ".local" / "bin" / "faric")
        if not Path(faric).is_file():
            self.skipTest("faric not installed")
        res = subprocess.run([faric, "css", str(build.SITE / "style.fari")], check=True, capture_output=True, text=True)
        self.assertEqual(res.stdout, (build.SITE / "style.css").read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
