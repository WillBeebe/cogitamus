// Package site builds and verifies the static Cogitamus public site.
package site

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/site/policy"
)

// Assets lists the public files copied verbatim from site/ into site/dist/.
var Assets = []string{
	"site.js", "style.css", "identity.css", "identity.js", "fonts.css",
	"tokens.css", "shell.css", "blueprint.css", "ecosystem.js",
	"engineering.html", "blue-jeans.html", "agents.md", "logo.svg", "favicon.svg",
	"favicon.png", "favicon.ico", "device-dark.svg", "device-light.svg",
	"preview.png", "robots.txt", "sitemap.xml",
}

type mediaSpec struct {
	name     string
	checksum string
}

var listeningRoomMedia = []mediaSpec{
	{name: "Blue-Jeans.mp4", checksum: "ad7b9d1ab37e191f56de0b7736a72cf754f35e364ae396079c70590d761fcf21"},
	{name: "Blue-Jeans-4K.mp4", checksum: "339bde7ae3a6c63792e31b8f876907ee070eedd05512dee2b94640762de88774"},
}

type lessonsReport struct {
	Runs []struct {
		First16 map[string]struct {
			Correct int `json:"correct"`
		} `json:"first16"`
	} `json:"runs"`
}

type patchReport struct {
	Policies struct {
		Shared109 struct {
			TotalPasses map[string]int `json:"total_passes"`
		} `json:"shared_109"`
	} `json:"policies"`
}

func point(radius, turn float64) string {
	a := 2 * math.Pi * (turn - 0.25)
	return fmt.Sprintf("%.2f %.2f", radius*math.Cos(a), radius*math.Sin(a))
}

// Ticks renders the 120 radial tick marks for the workbench dial SVG.
func Ticks() string {
	var minor, major strings.Builder
	for n := range 120 {
		turn := float64(n) / 120.0
		outer := 214.0
		if n%10 == 0 {
			outer = 219.0
		}
		seg := "M" + point(210, turn) + "L" + point(outer, turn)
		if n%10 == 0 {
			major.WriteString(seg)
		} else {
			minor.WriteString(seg)
		}
	}
	return `<path d="` + minor.String() + `"/><path d="` + major.String() + `"/>`
}

type dotPos struct {
	turn float64
	path string
}

// Dots renders one concentric-ring experiment group split at cut.
func Dots(sizes []int, cut int, width string, active bool) string {
	total := 0
	for _, s := range sizes {
		total += s
	}
	positions := make([]dotPos, 0, total)
	denom := float64(len(sizes) - 1)
	for k, size := range sizes {
		radius := 102.0 + float64(k)*99.0/denom
		for j := range size {
			turn := (float64(j) + 0.5) / float64(size)
			positions = append(positions, dotPos{
				turn: turn,
				path: "M" + point(radius, turn+0.004*float64(k)) + "h.01",
			})
		}
	}
	slices.SortFunc(positions, func(x, y dotPos) int {
		if x.turn < y.turn {
			return -1
		}
		if x.turn > y.turn {
			return 1
		}
		return strings.Compare(x.path, y.path)
	})

	var lowBuf, highBuf strings.Builder
	for i, p := range positions {
		if i < cut {
			lowBuf.WriteString(p.path)
		} else {
			highBuf.WriteString(p.path)
		}
	}
	visibility := ""
	if !active {
		visibility = ` display="none"`
	}
	return fmt.Sprintf(
		`<g data-total="%d" data-low="%d" stroke-width="%s"%s><path class="correct" d="%s"/><path class="correct" d="%s"/></g>`,
		len(positions), cut, width, visibility, lowBuf.String(), highBuf.String(),
	)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func copyTree(srcRoot, dstRoot string) error {
	return filepath.WalkDir(srcRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() || strings.HasSuffix(d.Name(), ".fari") {
			return nil
		}
		return copyFile(p, target)
	})
}

func assembleMedia(mediaDir, folder string) error {
	offsetsValid := true
	checksumsMatch := true
	var detail string

	for _, spec := range listeningRoomMedia {
		parts, err := filepath.Glob(filepath.Join(mediaDir, spec.name+".*"))
		if err != nil {
			return err
		}
		if len(parts) == 0 {
			// MP4 binaries are hosted externally rather than stored in git.
			continue
		}
		slices.Sort(parts)

		destPath := filepath.Join(folder, "media", "v1", spec.name)
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return err
		}
		movie, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}

		h := sha256.New()
		var offset int64
		for _, part := range parts {
			ext := strings.TrimPrefix(filepath.Ext(part), ".")
			wantOffset, err := strconv.ParseInt(ext, 10, 64)
			if err != nil || wantOffset != offset {
				offsetsValid = false
				detail = part
				break
			}
			raw, err := os.ReadFile(part)
			if err != nil {
				_ = movie.Close()
				return err
			}
			if _, err := h.Write(raw); err != nil {
				_ = movie.Close()
				return err
			}
			n, err := movie.Write(raw)
			if err != nil {
				_ = movie.Close()
				return err
			}
			offset += int64(n)
		}
		if closeErr := movie.Close(); closeErr != nil {
			return closeErr
		}
		if !offsetsValid {
			break
		}
		if hex.EncodeToString(h.Sum(nil)) != spec.checksum {
			checksumsMatch = false
			detail = spec.name
			break
		}
	}

	verdict, err := policy.VerifyMedia(offsetsValid, checksumsMatch)
	if err != nil {
		return err
	}
	switch verdict {
	case policy.MediaVerdictMediaOK:
		return nil
	case policy.MediaVerdictMediaUnexpectedOffset:
		return fmt.Errorf("unexpected media offset in %s", detail)
	case policy.MediaVerdictMediaChecksumMismatch:
		return fmt.Errorf("damaged or missing recording %s", detail)
	default:
		return fmt.Errorf("unexpected media verdict %d", verdict)
	}
}

func listeningRoom(siteDir, outDir string) error {
	folder := filepath.Join(outDir, "blue-jeans")
	if err := copyTree(filepath.Join(siteDir, "blue-jeans"), folder); err != nil {
		return err
	}
	mediaDir := filepath.Join(filepath.Dir(siteDir), "media", "blue-jeans", "v1")
	return assembleMedia(mediaDir, folder)
}

// Build generates the public static site under outDir from siteDir and sibling lab/ and media/.
func Build(siteDir, outDir string) error {
	repoDir := filepath.Dir(siteDir)
	labDir := filepath.Join(repoDir, "lab")

	inputs := []string{
		"lessons/train.jsonl",
		"lessons/results.json",
		"lessons/interaction.json",
		"patch/results.json",
	}
	data := make(map[string][]byte, len(inputs))
	var pinsBuf strings.Builder
	for _, name := range inputs {
		raw, err := os.ReadFile(filepath.Join(labDir, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		data[name] = raw
		sum := sha256.Sum256(raw)
		fmt.Fprintf(&pinsBuf, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}

	expectedPins, err := os.ReadFile(filepath.Join(labDir, "evidence.sha256"))
	if err != nil {
		return err
	}
	pinsMatch := pinsBuf.String() == string(expectedPins)

	var lessons lessonsReport
	if err := json.Unmarshal(data["lessons/results.json"], &lessons); err != nil {
		return err
	}
	if len(lessons.Runs) == 0 {
		return errors.New("lessons/results.json missing runs[0]")
	}
	scores := lessons.Runs[0].First16

	var patch patchReport
	if err := json.Unmarshal(data["patch/results.json"], &patch); err != nil {
		return err
	}
	passed := patch.Policies.Shared109.TotalPasses

	collective := []int{scores["silence"].Correct, scores["aligned"].Correct, scores["reset"].Correct}
	cogito := []int{passed["silent"], passed["honest"], passed["swap_twins"]}

	var a []int
	sumA := 0
	for n := 63; n < 130; n += 6 {
		a = append(a, n)
		sumA += n
	}
	var b []int
	sumB := 0
	for n := 80; n < 185; n += 8 {
		b = append(b, n)
		sumB += n
	}
	b = append(b, 200)
	sumB += 200

	evIn, err := policy.NewEvidenceInput(pinsMatch, uint64(collective[1]), uint64(sumA), uint64(cogito[1]), uint64(sumB))
	if err != nil {
		return err
	}
	evVerdict, err := policy.VerifyEvidence(evIn)
	if err != nil {
		return err
	}
	switch evVerdict {
	case policy.EvidenceVerdictEvidencePinsChanged:
		return errors.New("evidence changed. Run go test ./lab/check before building the site")
	case policy.EvidenceVerdictEvidenceLayoutMismatch:
		return errors.New("update the dot layout for the new experimental sample sizes")
	case policy.EvidenceVerdictEvidenceOK:
	default:
		return fmt.Errorf("unexpected evidence verdict %d", evVerdict)
	}

	rawPage, err := os.ReadFile(filepath.Join(siteDir, "index.html"))
	if err != nil {
		return err
	}
	page := string(rawPage)
	ticksSVG := Ticks()
	page = strings.ReplaceAll(page, `<g id="ticks" fill="none"></g>`, `<g id="ticks" fill="none">`+ticksSVG+`</g>`)
	marks := Dots(a, collective[0], "6.76", true) + Dots(b, cogito[0], "4.98", false)
	page = strings.ReplaceAll(page, `<g id="dots" stroke-linecap="round" fill="none"></g>`, `<g id="dots" stroke-linecap="round" fill="none">`+marks+`</g>`)
	scoresJSON := fmt.Sprintf("[[%d, %d, %d], [%d, %d, %d]]", collective[0], collective[1], collective[2], cogito[0], cogito[1], cogito[2])
	page = strings.ReplaceAll(page, `<figure>`, `<figure data-scores="`+scoresJSON+`">`)

	ok, err := policy.TemplateComplete(
		strings.Contains(page, "data-scores"),
		uint64(strings.Count(page, "data-total=")),
		strings.Contains(page, ticksSVG),
	)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("incomplete chart template")
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := listeningRoom(siteDir, outDir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(outDir, "results"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte(page), 0o644); err != nil {
		return err
	}
	for _, name := range Assets {
		if err := copyFile(filepath.Join(siteDir, name), filepath.Join(outDir, name)); err != nil {
			return err
		}
	}

	fontsSrc := filepath.Join(siteDir, "fonts")
	fontsDst := filepath.Join(outDir, "fonts")
	if err := os.MkdirAll(fontsDst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(fontsSrc)
	if err != nil {
		return err
	}
	slices.SortFunc(entries, func(x, y os.DirEntry) int {
		return strings.Compare(x.Name(), y.Name())
	})
	for _, ent := range entries {
		if ent.IsDir() || !ent.Type().IsRegular() {
			continue
		}
		if err := copyFile(filepath.Join(fontsSrc, ent.Name()), filepath.Join(fontsDst, ent.Name())); err != nil {
			return err
		}
	}

	for _, name := range []string{"lessons", "patch"} {
		if err := os.WriteFile(filepath.Join(outDir, "results", name+".json"), data[name+"/results.json"], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// StripGeneratedHeader strips the single-line faricss banner when present.
func StripGeneratedHeader(css []byte) []byte {
	if bytes.HasPrefix(css, []byte("/* Code generated by faricss.")) {
		if idx := bytes.IndexByte(css, '\n'); idx >= 0 {
			return css[idx+1:]
		}
	}
	return css
}
