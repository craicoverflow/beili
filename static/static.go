// Package static embeds the vendored Tailwind build, htmx runtime and the
// app's own script so the app never fetches assets from a CDN at request time —
// see CLAUDE.md/task report #12 (external CDN dependency broke the app for HA
// users behind an air-gapped or ingress-only network).
package static

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
)

//go:embed app.css app.js htmx.min.js manifest.webmanifest sw.js icon-192.png icon-512.png apple-touch-icon.png
var FS embed.FS

var hashes = func() map[string]string {
	m := map[string]string{}
	for _, name := range []string{"app.css", "app.js", "htmx.min.js"} {
		data, err := FS.ReadFile(name)
		if err != nil {
			panic(err) // embedded above
		}
		sum := sha256.Sum256(data)
		m[name] = hex.EncodeToString(sum[:6])
	}
	return m
}()

// URL returns the address of an asset. It changes with the content, so a proxy
// or browser cache cannot pair a new page with an old stylesheet or script.
func URL(basePath, name string) string {
	return basePath + "/static/" + name + "?v=" + hashes[name]
}
