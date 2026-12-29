package shopping

import "strings"

// Key is what two names of the same ingredient have in common. It ignores the
// prep note, capitals, extra spaces and a simple plural of the last word. It is
// for comparing only, never for display: "berry" and "berries" are both
// "berri".
func Key(name string) string {
	words := strings.Fields(strings.ToLower(trimPrep(name)))
	if len(words) == 0 {
		return ""
	}
	words[len(words)-1] = stem(words[len(words)-1])
	return strings.Join(words, " ")
}

// stem takes a word and its plural to the same text without having to know
// which of the two it was given.
func stem(w string) string {
	// "swiss", "hummus" and "anis" end in an s that is not a plural.
	for _, suffix := range []string{"ss", "us", "is"} {
		if strings.HasSuffix(w, suffix) {
			return w
		}
	}
	w = strings.TrimSuffix(strings.TrimSuffix(w, "s"), "e")
	if before, ok := strings.CutSuffix(w, "y"); ok {
		return before + "i"
	}
	return w
}
