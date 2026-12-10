//go:build !dev

package security

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed manifest.json
var embeddedManifestJSON []byte

const devBypassAllowed = false

// IsDevBuild reports whether the binary was built with the dev build tag.
func IsDevBuild() bool {
	return devBypassAllowed
}

// LoadEmbeddedManifest parses the release-embedded SHA-256 manifest.
func LoadEmbeddedManifest() (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(embeddedManifestJSON, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse embedded manifest: %w", err)
	}
	if m.Files == nil {
		m.Files = map[string]string{}
	}
	return m, nil
}
