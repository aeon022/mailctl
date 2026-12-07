package mail

import "testing"

func TestCleanAndDisplayFrom(t *testing.T) {
	if got := displayFrom("Chef <chef@firma.at>\x1b]52;", "evil@x"); got != "Chef ‹chef@firma.at›]52; <evil@x>" {
		t.Fatalf("%q", got)
	}
}
