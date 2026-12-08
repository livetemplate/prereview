package execrun

import "strings"

// A review of a file shows only the file, so a file the run asks the reviewer
// to approve says at its top what it is and what approving it does.

// bannerEnd closes a banner. The page does not show it.
const bannerEnd = "<!-- prereview: end of banner -->"

// withBanner returns text under a banner with title and what, replacing a
// banner it already has.
func withBanner(title, what, text string) string {
	return "# " + title + "\n\n> " + what + "\n\n" + bannerEnd + "\n\n" + strings.TrimSpace(withoutBanner(text)) + "\n"
}

// withoutBanner returns text with its banner taken off.
func withoutBanner(text string) string {
	if _, rest, found := strings.Cut(text, bannerEnd); found {
		return strings.TrimLeft(rest, "\n")
	}
	return text
}

// keptBanner reports whether page still opens with the banner fresh has: a
// change to it could hide what follows, or draw it as something else.
func keptBanner(page, fresh string) bool {
	banner, _, _ := strings.Cut(fresh, bannerEnd)
	return strings.HasPrefix(page, banner+bannerEnd)
}
