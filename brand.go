package main

import "strings"

// The public identity of the site. After changing the name run
// python3 scripts/art.py, which draws it in the header and social images.
const (
	siteName = "Prossima Tappa"
	siteSlug = "prossimatappa" // Downloaded files and reserved names. Letters and digits only.
)

// Texts, templates and the web manifest write the name as {site}.
func branded(s string) string { return strings.ReplaceAll(s, "{site}", siteName) }
