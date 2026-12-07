package mail

import (
	"strings"
	"unicode"
)

// clean drops control characters (terminal escape sequences) from text that
// other people wrote. Newlines and tabs stay.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// displayFrom keeps a sender from faking an address inside the display name.
func displayFrom(name, addr string) string {
	return strings.NewReplacer("<", "‹", ">", "›", "\n", " ").Replace(clean(name)) + " <" + clean(addr) + ">"
}
