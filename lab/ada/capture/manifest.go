package capture

import (
	"encoding/json"
	"fmt"
	"os"
)

// ManifestSchemaVersion is the expected schema_version for Ada 07 manifests.
const ManifestSchemaVersion = "ada07-manifest/v1"

// Manifest represents the versioned Ada 07 offline case matrix specification.
type Manifest struct {
	SchemaVersion  string         `json:"schema_version"`
	ProvenanceNote string         `json:"provenance_note"`
	Splits         map[string]int `json:"splits"`
	Cases          []ManifestCase `json:"cases"`
}

// ManifestCase represents a single fixture specification in manifest.json.
type ManifestCase struct {
	ID              string   `json:"id"`
	Group           string   `json:"group"`
	SourceCluster   string   `json:"source_cluster"`
	Split           string   `json:"split"`
	Scored          bool     `json:"scored"`
	Utterance       string   `json:"utterance"`
	PausesMS        []int    `json:"pauses_ms"`
	ExpectedFact    string   `json:"expected_fact"`
	SupersededFacts []string `json:"superseded_facts"`
	Check           string   `json:"check"`
	Provenance      string   `json:"provenance"`
}

// LoadManifest reads and validates an Ada 07 manifest JSON file.
func LoadManifest(path string) (*Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Validate checks schema version, required fields, and distinct source clusters.
func (m *Manifest) Validate() error {
	if m.SchemaVersion != ManifestSchemaVersion {
		return fmt.Errorf("unexpected schema_version %q: want %q", m.SchemaVersion, ManifestSchemaVersion)
	}
	if m.ProvenanceNote == "" {
		return fmt.Errorf("missing provenance_note")
	}
	seenIDs := make(map[string]bool, len(m.Cases))
	seenClusters := make(map[string]bool, len(m.Cases))
	for i, c := range m.Cases {
		if c.ID == "" || c.Group == "" || c.SourceCluster == "" || c.Split == "" || c.Check == "" || c.Provenance == "" {
			return fmt.Errorf("case[%d] (%q) missing required metadata fields", i, c.ID)
		}
		if seenIDs[c.ID] {
			return fmt.Errorf("duplicate case id %q", c.ID)
		}
		seenIDs[c.ID] = true
		if seenClusters[c.SourceCluster] {
			return fmt.Errorf("duplicate source_cluster %q", c.SourceCluster)
		}
		seenClusters[c.SourceCluster] = true
		if len(c.PausesMS) == 0 {
			return fmt.Errorf("case %q has empty pauses_ms", c.ID)
		}
		for _, p := range c.PausesMS {
			if p < 0 {
				return fmt.Errorf("case %q has negative pause %d", c.ID, p)
			}
		}
	}
	return nil
}
