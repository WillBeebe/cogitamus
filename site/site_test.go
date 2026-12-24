package site_test

import (
	"bytes"
	"encoding/json"
	"html"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/site"
	"github.com/WillBeebe/cogitamus/site/policy"
)

type parsedPage struct {
	urls         map[string]bool
	ids          map[string]bool
	rings        [][]int
	scores       [][]int
	inlineStyles []string
}

var (
	tagRE      = regexp.MustCompile(`(?is)<([a-zA-Z0-9]+)([^>]*)>`)
	attrRE     = regexp.MustCompile(`([a-zA-Z_:][a-zA-Z0-9_.:-]*)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	fontURLRE  = regexp.MustCompile(`url\("([^"]+)"\)`)
	mdLinkRE   = regexp.MustCompile(`\]\(([^ )]+)\)`)
	navRailRE  = regexp.MustCompile(`(?s)<nav[^>]*aria-label="Catena ecosystem"[^>]*>(.*?)</nav>`)
	navLinkRE  = regexp.MustCompile(`<a[^>]*>([^<]+)</a>`)
	cssBanRE   = regexp.MustCompile(`@import\b|url\(`)
)

func parsePage(t *testing.T, source string) parsedPage {
	t.Helper()
	p := parsedPage{
		urls: make(map[string]bool),
		ids:  make(map[string]bool),
	}
	for _, m := range tagRE.FindAllStringSubmatch(source, -1) {
		tag := strings.ToLower(m[1])
		rawAttrs := m[2]
		attrs := make(map[string]string)
		for _, am := range attrRE.FindAllStringSubmatch(rawAttrs, -1) {
			key := strings.ToLower(am[1])
			val := am[2]
			if val == "" {
				val = am[3]
			}
			attrs[key] = html.UnescapeString(val)
		}
		if _, ok := attrs["style"]; ok {
			p.inlineStyles = append(p.inlineStyles, tag+"#"+attrs["id"])
		}
		if tag == "style" {
			p.inlineStyles = append(p.inlineStyles, "style-tag")
		}
		if id, ok := attrs["id"]; ok {
			p.ids[id] = true
		}
		for _, key := range []string{"href", "src"} {
			if v, ok := attrs[key]; ok {
				p.urls[v] = true
			}
		}
		if tag == "figure" {
			if raw, ok := attrs["data-scores"]; ok {
				if err := json.Unmarshal([]byte(raw), &p.scores); err != nil {
					t.Fatalf("invalid data-scores %q: %v", raw, err)
				}
			}
		}
		if tag == "g" {
			if _, ok := attrs["data-total"]; ok {
				p.rings = append(p.rings, nil)
			}
		}
		if tag == "path" && attrs["class"] == "correct" {
			if len(p.rings) == 0 {
				t.Fatal("found path.correct outside ring group")
			}
			idx := len(p.rings) - 1
			p.rings[idx] = append(p.rings[idx], strings.Count(attrs["d"], "h.01"))
		}
	}
	return p
}

func buildFixture(t *testing.T) (siteDir, repoDir, outDir string, page parsedPage, indexSrc string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	siteDir = wd
	if _, err := os.Stat(filepath.Join(siteDir, "index.html")); err != nil {
		t.Fatalf("expected site dir at %s: %v", siteDir, err)
	}
	repoDir = filepath.Dir(siteDir)
	outDir = t.TempDir()
	if err := site.Build(siteDir, outDir); err != nil {
		t.Fatalf("site.Build failed: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	indexSrc = string(raw)
	page = parsePage(t, indexSrc)
	return siteDir, repoDir, outDir, page, indexSrc
}

func mustFileNonEmpty(t *testing.T, p string) {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("missing %s: %v", p, err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		t.Fatalf("expected non-empty regular file at %s", p)
	}
}

func TestListeningRoom(t *testing.T) {
	_, _, outDir, page, _ := buildFixture(t)
	if !page.urls["./blue-jeans.html"] {
		t.Fatal("index.html missing ./blue-jeans.html link")
	}
	roomRaw, err := os.ReadFile(filepath.Join(outDir, "blue-jeans.html"))
	if err != nil {
		t.Fatal(err)
	}
	room := parsePage(t, string(roomRaw))
	hygiene, err := policy.PageHygieneOk(uint64(len(room.inlineStyles)), 0)
	if err != nil || !hygiene {
		t.Fatalf("blue-jeans.html inline styles detected: %v (err=%v)", room.inlineStyles, err)
	}
	externalMP4 := map[string]bool{
		"blue-jeans/media/v1/Blue-Jeans.mp4":    true,
		"blue-jeans/media/v1/Blue-Jeans-4K.mp4": true,
	}
	for u := range room.urls {
		if strings.HasPrefix(u, "./") {
			target := strings.SplitN(strings.TrimPrefix(u, "./"), "#", 2)[0]
			if target != "" && !externalMP4[target] {
				if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(target))); err != nil {
					t.Fatalf("missing room URL target %s: %v", u, err)
				}
			}
		}
	}
	for _, name := range []string{"original.flac", "restored.flac", "cover.jpg", "peaks.json"} {
		mustFileNonEmpty(t, filepath.Join(outDir, "blue-jeans", "media", "v1", name))
	}
	for _, name := range []string{"mic.js", "worklet.js", "core.js"} {
		mustFileNonEmpty(t, filepath.Join(outDir, "blue-jeans", "stream", name))
	}
	for _, id := range []string{"original", "restored", "mic", "player", "file", "audioOnly"} {
		if !room.ids[id] {
			t.Fatalf("blue-jeans.html missing id %q", id)
		}
	}
}

func TestDecisionCounts(t *testing.T) {
	_, _, _, page, _ := buildFixture(t)
	want := [][]int{{384, 1152, 384}, {1024, 2048, 0}}
	if len(page.scores) != len(want) {
		t.Fatalf("scores len = %d, want %d (%v)", len(page.scores), len(want), page.scores)
	}
	for i := range want {
		if !slices.Equal(page.scores[i], want[i]) {
			t.Fatalf("scores[%d] = %v, want %v", i, page.scores[i], want[i])
		}
	}
	if len(page.rings) != 2 {
		t.Fatalf("got %d rings, want 2", len(page.rings))
	}
	for i, ring := range page.rings {
		if len(ring) != 2 {
			t.Fatalf("ring[%d] paths = %d, want 2", i, len(ring))
		}
		sc := page.scores[i]
		in, err := policy.NewRingInput(
			uint64(ring[0]+ring[1]),
			uint64(ring[0]),
			uint64(sc[0]),
			uint64(sc[1]),
			uint64(sc[2]),
		)
		if err != nil {
			t.Fatal(err)
		}
		ok, err := policy.RingMatchesScores(in)
		if err != nil || !ok {
			t.Fatalf("ring %d failed policy.RingMatchesScores: ok=%v err=%v (ring=%v scores=%v)", i, ok, err, ring, sc)
		}
	}
}

func TestOriginalReports(t *testing.T) {
	_, repoDir, outDir, _, _ := buildFixture(t)
	for _, name := range []string{"lessons", "patch"} {
		got, err := os.ReadFile(filepath.Join(outDir, "results", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(repoDir, "lab", name, "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("results/%s.json differs from lab/%s/results.json", name, name)
		}
	}
}

func TestSiteLinksAndLockedRail(t *testing.T) {
	_, _, outDir, page, indexSrc := buildFixture(t)
	for u := range page.urls {
		if strings.HasPrefix(u, "/") {
			mustFileNonEmpty(t, filepath.Join(outDir, filepath.FromSlash(strings.TrimPrefix(u, "/"))))
		}
	}
	agentsRaw, err := os.ReadFile(filepath.Join(outDir, "agents.md"))
	if err != nil {
		t.Fatal(err)
	}
	agentsTxt := string(agentsRaw)
	for _, name := range strings.Fields("fari nexum nectere catena comlink fides fabrica speculum vestigium") {
		u := "https://" + name + ".fyi/"
		if !page.urls[u] {
			t.Fatalf("index.html missing %s", u)
		}
		if !strings.Contains(agentsTxt, u) {
			t.Fatalf("agents.md missing %s", u)
		}
	}
	for _, retired := range []string{"https://pactum.fyi/", "https://conspectus.fyi/"} {
		if page.urls[retired] {
			t.Fatalf("index.html still references retired URL %s", retired)
		}
		if strings.Contains(agentsTxt, retired) {
			t.Fatalf("agents.md still references retired URL %s", retired)
		}
	}
	for _, extra := range []string{
		"https://fari.fyi/memoria/",
		"https://eventum.fyi/",
		"./engineering.html",
	} {
		if !page.urls[extra] {
			t.Fatalf("index.html missing %s", extra)
		}
	}
	rail := navRailRE.FindStringSubmatch(indexSrc)
	if rail == nil {
		t.Fatal("missing Catena ecosystem rail")
	}
	var gotLabels []string
	for _, lm := range navLinkRE.FindAllStringSubmatch(rail[1], -1) {
		gotLabels = append(gotLabels, strings.TrimSpace(lm[1]))
	}
	wantLabels := []string{"Cogitamus", "Catena", "Nectere", "Fari", "Comlink", "Nexum", "Memoria", "Eventum"}
	if len(gotLabels) < len(wantLabels) || !slices.Equal(gotLabels[:8], wantLabels) {
		t.Fatalf("ecosystem rail labels = %v, want prefix %v", gotLabels, wantLabels)
	}
}

func TestRepeatNavigation(t *testing.T) {
	_, _, _, page, _ := buildFixture(t)
	for u := range page.urls {
		if strings.HasPrefix(u, "#") {
			id := strings.TrimPrefix(u, "#")
			if !page.ids[id] {
				t.Fatalf("fragment %s missing target id", u)
			}
		}
	}
	for _, req := range []string{"loop", "cogito", "collective", "workbench", "fleet", "labs", "notes"} {
		if !page.ids[req] {
			t.Fatalf("missing required anchor %q", req)
		}
	}
}

func TestReadmes(t *testing.T) {
	_, repoDir, _, _, _ := buildFixture(t)
	err := filepath.WalkDir(repoDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			// Skip VCS metadata, build artifacts, and historical testdata archives.
			if name == ".git" || name == "dist" || name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range mdLinkRE.FindAllStringSubmatch(string(raw), -1) {
			target := m[1]
			if strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "#") {
				continue
			}
			rel := strings.SplitN(target, "#", 2)[0]
			if rel == "" {
				continue
			}
			resolved := filepath.Join(filepath.Dir(p), filepath.FromSlash(rel))
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("broken markdown link in %s: %s (%v)", p, target, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestIdentityFontsCSPAndAssets(t *testing.T) {
	_, repoDir, outDir, page, indexSrc := buildFixture(t)
	for _, name := range []string{
		"fonts.css", "identity.css", "identity.js", "tokens.css", "shell.css",
		"blueprint.css", "ecosystem.js", "style.css", "site.js",
		"engineering.html", "favicon.svg", "favicon.ico",
		"device-dark.svg", "device-light.svg",
	} {
		mustFileNonEmpty(t, filepath.Join(outDir, name))
	}
	for _, fontAsset := range []string{
		"fonts/caprasimo.woff2",
		"fonts/caprasimo-OFL.txt",
		"fonts/instrument-sans.woff2",
		"fonts/instrument-sans-OFL.txt",
		"fonts/ibm-plex-mono-400.woff2",
		"fonts/ibm-plex-mono-500.woff2",
		"fonts/ibm-plex-mono-600.woff2",
		"fonts/ibm-plex-mono-OFL.txt",
	} {
		mustFileNonEmpty(t, filepath.Join(outDir, filepath.FromSlash(fontAsset)))
	}

	fontsCSS, err := os.ReadFile(filepath.Join(outDir, "fonts.css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range fontURLRE.FindAllStringSubmatch(string(fontsCSS), -1) {
		mustFileNonEmpty(t, filepath.Join(outDir, filepath.FromSlash(m[1])))
	}

	for u := range page.urls {
		if strings.HasPrefix(u, "./") && u != "./" {
			target := strings.SplitN(strings.TrimPrefix(u, "./"), "#", 2)[0]
			if target != "" {
				mustFileNonEmpty(t, filepath.Join(outDir, filepath.FromSlash(target)))
			}
		}
	}

	wantLogo, err := os.ReadFile(filepath.Join(repoDir, "assets", "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	gotLogo, err := os.ReadFile(filepath.Join(outDir, "logo.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wantLogo, gotLogo) {
		t.Fatal("dist/logo.svg differs from assets/logo.svg")
	}

	for _, cssName := range []string{"identity.css", "style.css"} {
		cssRaw, err := os.ReadFile(filepath.Join(outDir, cssName))
		if err != nil {
			t.Fatal(err)
		}
		if cssBanRE.Match(cssRaw) {
			t.Fatalf("%s must not contain @import or url()", cssName)
		}
	}

	ok, err := policy.PageHygieneOk(uint64(len(page.inlineStyles)), 0)
	if err != nil || !ok {
		t.Fatalf("index.html must not contain inline styles: %v (err=%v)", page.inlineStyles, err)
	}

	vercelRaw, err := os.ReadFile(filepath.Join(repoDir, "vercel.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vercel struct {
		BuildCommand string `json:"buildCommand"`
		Headers      []struct {
			Headers []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"headers"`
		} `json:"headers"`
	}
	if err := json.Unmarshal(vercelRaw, &vercel); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(vercel.BuildCommand, "python") {
		t.Fatalf("vercel.json buildCommand still references python: %q", vercel.BuildCommand)
	}
	var csp string
	for _, rule := range vercel.Headers {
		for _, h := range rule.Headers {
			if h.Key == "Content-Security-Policy" {
				csp = h.Value
			}
		}
	}
	if !strings.Contains(csp, "style-src 'self'") || !strings.Contains(csp, "font-src 'self'") {
		t.Fatalf("unexpected CSP: %q", csp)
	}

	for _, req := range []string{
		`data-project="cogitamus"`,
		`data-page="index"`,
		`data-cid-mount="cogitamus"`,
		`aria-label="Catena ecosystem"`,
	} {
		if !strings.Contains(indexSrc, req) {
			t.Fatalf("index.html missing %s", req)
		}
	}
	if strings.Contains(indexSrc, "data-eco-theme-toggle") {
		t.Fatal("index.html must not contain data-eco-theme-toggle")
	}

	readmeRaw, err := os.ReadFile(filepath.Join(repoDir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(readmeRaw)
	for _, bad := range []string{"◉", `src="assets/logo.svg"`} {
		if strings.Contains(readme, bad) {
			t.Fatalf("README.md contains forbidden %q", bad)
		}
	}
	for _, req := range []string{
		`srcset="assets/stack-dark.svg"`,
		`srcset="assets/stack-light.svg"`,
		"https://cogitamus.fyi/engineering.html",
		"https://cogitamus.fyi/engineering.html#loop",
		"https://catena.fyi/",
		"https://nectere.fyi/",
		"https://cogitamus.fyi/",
		"https://fari.fyi/",
		"https://comlink.fyi/",
		"https://nexum.fyi/",
		"https://fari.fyi/memoria/",
		"https://eventum.fyi/",
	} {
		if !strings.Contains(readme, req) {
			t.Fatalf("README.md missing %q", req)
		}
	}
}

func TestEngineeringBlueprintsAndPublicLinks(t *testing.T) {
	_, _, outDir, _, _ := buildFixture(t)
	engRaw, err := os.ReadFile(filepath.Join(outDir, "engineering.html"))
	if err != nil {
		t.Fatal(err)
	}
	engSrc := string(engRaw)
	engPage := parsePage(t, engSrc)

	for _, asset := range []string{"./fonts.css", "./tokens.css", "./shell.css", "./blueprint.css", "./identity.css", "./ecosystem.js"} {
		if !engPage.urls[asset] {
			t.Fatalf("engineering.html missing %s", asset)
		}
	}
	if engPage.urls["./style.css"] {
		t.Fatal("engineering.html must not link ./style.css")
	}
	for _, plate := range []string{"cat-cog-001", "cat-cog-002", "cat-cog-003", "cat-cog-004"} {
		if !strings.Contains(engSrc, `data-bp-id="`+plate+`"`) {
			t.Fatalf("engineering.html missing %s", plate)
		}
	}
	if !engPage.ids["loop"] {
		t.Fatal("engineering.html missing loop id")
	}
	for u := range engPage.urls {
		if strings.HasPrefix(u, "./") && u != "./" {
			target := strings.SplitN(strings.TrimPrefix(u, "./"), "#", 2)[0]
			if target != "" {
				mustFileNonEmpty(t, filepath.Join(outDir, filepath.FromSlash(target)))
			}
		}
		if strings.HasPrefix(u, "#") && !engPage.ids[strings.TrimPrefix(u, "#")] {
			t.Fatalf("engineering.html missing fragment id %s", u)
		}
	}

	sitemapRaw, err := os.ReadFile(filepath.Join(outDir, "sitemap.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sitemapRaw), "https://cogitamus.fyi/engineering.html") {
		t.Fatal("sitemap.xml missing engineering.html")
	}

	forbidden := []string{"localhost", "127.0.0.1", "../shared/", "memoria.fyi", "topnav-preview", "Mock Review Hub"}
	for _, fname := range []string{"index.html", "engineering.html", "ecosystem.js", "site.js"} {
		raw, err := os.ReadFile(filepath.Join(outDir, fname))
		if err != nil {
			t.Fatal(err)
		}
		txt := string(raw)
		hits := 0
		for _, bad := range forbidden {
			if strings.Contains(txt, bad) {
				hits++
				t.Errorf("%s contains forbidden %q", fname, bad)
			}
		}
		inlineCount := 0
		if fname == "index.html" {
			inlineCount = len(parsePage(t, txt).inlineStyles)
		} else if fname == "engineering.html" {
			inlineCount = len(engPage.inlineStyles)
		}
		ok, err := policy.PageHygieneOk(uint64(inlineCount), uint64(hits))
		if err != nil || !ok {
			t.Fatalf("%s failed policy.PageHygieneOk(inline=%d, forbidden=%d): ok=%v err=%v", fname, inlineCount, hits, ok, err)
		}
	}
}

func findFaric() string {
	if env := os.Getenv("FARIC"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	if p, err := exec.LookPath("faric"); err == nil {
		return p
	}
	for _, cand := range []string{
		"/tmp/catena-faric-bin/faric",
		filepath.Join(os.Getenv("HOME"), ".local", "bin", "faric"),
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	return ""
}

func TestStylesheetsGeneratedAndPythonAbsent(t *testing.T) {
	siteDir, _, _, _, _ := buildFixture(t)

	// Confirm zero Python files and zero handwritten non-font CSS files under site/.
	err := filepath.WalkDir(siteDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(siteDir, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "dist" {
				return filepath.SkipDir
			}
			if d.Name() == "__pycache__" {
				t.Errorf("stale Python cache dir in site: %s", rel)
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".py") || strings.HasSuffix(d.Name(), ".pyc") {
			t.Errorf("unexpected Python file in site: %s", rel)
		}
		if strings.HasSuffix(d.Name(), ".css") && rel != "fonts.css" {
			fariPath := strings.TrimSuffix(p, ".css") + ".fari"
			if _, err := os.Stat(fariPath); err != nil {
				t.Errorf("handwritten CSS %s missing sibling .fari source", rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"blueprint", "identity", "shell", "tokens", "blue-jeans/room"} {
		cssPath := filepath.Join(siteDir, filepath.FromSlash(name)+".css")
		raw, err := os.ReadFile(cssPath)
		if err != nil {
			t.Fatal(err)
		}
		wantHdr := "/* Code generated by faricss. Sources: " + filepath.Base(name) + ".fari. DO NOT EDIT. */\n"
		if !strings.HasPrefix(string(raw), wantHdr) {
			t.Fatalf("%s missing expected faricss header %q", name+".css", wantHdr)
		}
	}

	faric := findFaric()
	if faric == "" {
		t.Skip("faric not installed")
	}
	for _, name := range []string{"blueprint", "identity", "shell", "tokens", "style", "blue-jeans/room"} {
		fariPath := filepath.Join(siteDir, filepath.FromSlash(name)+".fari")
		cssPath := filepath.Join(siteDir, filepath.FromSlash(name)+".css")
		out, err := exec.Command(faric, "css", fariPath).Output()
		if err != nil {
			t.Fatalf("faric css %s: %v", name, err)
		}
		got, err := os.ReadFile(cssPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(site.StripGeneratedHeader(got), out) {
			t.Errorf("%s.css is out of date with %s.fari", name, name)
		}
	}
}

func TestPolicyEdgeCases(t *testing.T) {
	cases := []struct {
		name              string
		pinsMatch         bool
		collectiveAligned uint64
		collectiveSum     uint64
		cogitoHonest      uint64
		cogitoSum         uint64
		want              policy.EvidenceVerdict
	}{
		{"ok", true, 1152, 1152, 2048, 2048, policy.EvidenceVerdictEvidenceOK},
		{"pins_changed", false, 1152, 1152, 2048, 2048, policy.EvidenceVerdictEvidencePinsChanged},
		{"collective_mismatch", true, 1151, 1152, 2048, 2048, policy.EvidenceVerdictEvidenceLayoutMismatch},
		{"cogito_mismatch", true, 1152, 1152, 2047, 2048, policy.EvidenceVerdictEvidenceLayoutMismatch},
	}
	for _, tc := range cases {
		in, err := policy.NewEvidenceInput(tc.pinsMatch, tc.collectiveAligned, tc.collectiveSum, tc.cogitoHonest, tc.cogitoSum)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got, err := policy.VerifyEvidence(in)
		if err != nil || got != tc.want {
			t.Fatalf("%s: got (%v, %v), want %v", tc.name, got, err, tc.want)
		}
	}

	if v, err := policy.VerifyMedia(false, true); err != nil || v != policy.MediaVerdictMediaUnexpectedOffset {
		t.Fatalf("VerifyMedia(false, true) = (%v, %v)", v, err)
	}
	if v, err := policy.VerifyMedia(true, false); err != nil || v != policy.MediaVerdictMediaChecksumMismatch {
		t.Fatalf("VerifyMedia(true, false) = (%v, %v)", v, err)
	}
	if ok, err := policy.TemplateComplete(true, 1, true); err != nil || ok {
		t.Fatalf("TemplateComplete(true, 1, true) = (%v, %v), want false", ok, err)
	}
	badRing, err := policy.NewRingInput(1152, 384, 384, 1152, 99)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := policy.RingMatchesScores(badRing); err != nil || ok {
		t.Fatalf("RingMatchesScores(reset=99) = (%v, %v), want false", ok, err)
	}
}
