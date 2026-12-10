//go:build dev

package security

const devBypassAllowed = true

// IsDevBuild reports whether the binary was built with the dev build tag.
func IsDevBuild() bool {
	return devBypassAllowed
}

// LoadEmbeddedManifest returns an empty manifest in dev builds.
func LoadEmbeddedManifest() (Manifest, error) {
	return Manifest{Files: map[string]string{}}, nil
}
