package rdp

import (
	"strings"
	"testing"
)

func TestClientName(t *testing.T) {
	for host, want := range map[string]string{
		"build-box":                       "build-box",
		"build-box.lan.example.com":       "build-box",
		"a-very-long-workstation-name":    "a-very-long-wor",
		"čćžšđ-računar-u-kancelariji.lan": "čćžšđ-računar-u",
		"":                                "rdp",
		" ":                               "rdp",
	} {
		if got := clientName(host); got != want {
			t.Errorf("%q: %q, want %q", host, got, want)
		}
	}

	if c := NewClient("h:3389", "", "u", "p", WithClientName("other.example")); c.name != "other" {
		t.Errorf("WithClientName: %q", c.name)
	}

	if c := NewClient("h:3389", "", "u", "p"); c.name == "" || strings.Contains(c.name, ".") {
		t.Errorf("default name %q", c.name)
	}
}
