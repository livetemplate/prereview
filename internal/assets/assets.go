// Package assets embeds the livetemplate client browser bundle (JS + CSS)
// and the JetBrains Mono webfont so handcar ships as a self-contained
// binary with no CDN dependency (it is reviewed on a remote box over a private network,
// often offline).
//
// The files in client/ are populated by `make sync-client`, which copies them
// from the @livetemplate/client version pinned in handlers/package.json.
// handlers/handcar-handlers.js is handcar's own attribute handlers, built
// from handlers/src by `make build-handlers`. Both are committed, so
// `go install` works without running make.
//
// fonts/ holds the static Regular (400) and Bold (700) JetBrains Mono
// woff2 (SIL OFL 1.1, see fonts/OFL.txt) — prose needs only those two
// weights; other weights/italics synthesize. These ARE committed.
//
// mermaid.min.js is the pinned mermaid UMD bundle, committed for the same
// offline reason — the only third-party JS we ship besides the livetemplate
// client.
package assets

import (
	_ "embed"
)

//go:embed client/livetemplate-client.browser.js
var clientJS []byte

//go:embed client/livetemplate.css
var clientCSS []byte

//go:embed handlers/handcar-handlers.js
var handlersJS []byte

// picoCSS is the pinned Pico CSS v2.1.1 minified stylesheet (MIT). It was
// previously loaded from a jsdelivr CDN <link>, which silently broke the
// styling when handcar runs offline (its primary mode — reviewed over
// a remote box). Vendored + embedded so the binary stays truly
// self-contained, matching the JetBrains Mono fonts and mermaid bundle.
//
//go:embed pico.min.css
var picoCSS []byte

// icon is handcar's mark, the pages' favicon (mockups/handcar/icon.svg).
//
//go:embed icon.svg
var icon []byte

// handcarCSS is handcar's own stylesheet. It was previously a large inline
// <style> block in handcar.tmpl; extracted to a served asset so the template
// shows its HTML structure rather than ~1340 lines of CSS. Embedded (not a CDN
// link) so the binary stays self-contained and offline-safe, matching pico.
//
//go:embed handcar.css
var handcarCSS []byte

//go:embed fonts/JetBrainsMono-Regular.woff2
var fontRegular []byte

//go:embed fonts/JetBrainsMono-Bold.woff2
var fontBold []byte

// Geist (SIL OFL 1.1, see fonts/Geist-OFL.txt) is the reading sans: the UI
// chrome and ALL prose (comment bodies, rendered Markdown) use it, while
// JetBrains Mono is reserved for code, diffs, and inline `code` spans. Three
// weights ship — 400/500/600 cover body, medium chrome, and headings/strong.
//
//go:embed fonts/Geist-Regular.woff2
var geistRegular []byte

//go:embed fonts/Geist-Medium.woff2
var geistMedium []byte

//go:embed fonts/Geist-SemiBold.woff2
var geistSemiBold []byte

// mermaidJS is the pinned mermaid UMD bundle (v11.15.0). It is self-contained
// (no dynamic import()), so every bundled diagram type renders offline. The
// browser fetches it lazily — only when a page contains a ```mermaid fence.
//
//go:embed mermaid.min.js
var mermaidJS []byte

// ClientJS returns the embedded livetemplate client browser bundle.
func ClientJS() []byte { return clientJS }

// HandlersJS returns handcar's attribute handlers, which register with the
// client through its public API.
func HandlersJS() []byte { return handlersJS }

// ClientCSS returns the embedded livetemplate shared stylesheet.
func ClientCSS() []byte { return clientCSS }

// PicoCSS returns the embedded Pico CSS v2.1.1 stylesheet.
func PicoCSS() []byte { return picoCSS }

// HandcarCSS returns handcar's own stylesheet (extracted from the template).
func HandcarCSS() []byte { return handcarCSS }

// Icon is handcar's mark as SVG, served as /icon.svg.
func Icon() []byte { return icon }

// FontRegular returns the embedded JetBrains Mono Regular (400) woff2.
func FontRegular() []byte { return fontRegular }

// FontBold returns the embedded JetBrains Mono Bold (700) woff2.
func FontBold() []byte { return fontBold }

// GeistRegular returns the embedded Geist 400 (body/prose) woff2.
func GeistRegular() []byte { return geistRegular }

// GeistMedium returns the embedded Geist 500 (chrome/buttons) woff2.
func GeistMedium() []byte { return geistMedium }

// GeistSemiBold returns the embedded Geist 600 (headings/strong) woff2.
func GeistSemiBold() []byte { return geistSemiBold }

// MermaidJS returns the embedded mermaid UMD bundle.
func MermaidJS() []byte { return mermaidJS }
