package richedit

import (
	"strings"
	"testing"

	"github.com/one337/murmel/internal/i18n"
)

// A typed address is inserted without spaces at its ends; without a
// scheme an e-mail address gets mailto: and every other address https://,
// also a host with a port (which a URL parser reads as a scheme).
func TestLinkAddress(t *testing.T) {
	for _, c := range []struct{ typed, want string }{
		{"", ""},
		{"   ", ""},
		{" https://example.org/a ", "https://example.org/a"},
		{"HTTPS://EXAMPLE.ORG", "HTTPS://EXAMPLE.ORG"},
		{"example.org", "https://example.org"},
		{"wiki.example.org/regeln?x=1", "https://wiki.example.org/regeln?x=1"},
		{"example.org:443", "https://example.org:443"},
		{"localhost:8080/x", "https://localhost:8080/x"},
		{"name@example.org", "mailto:name@example.org"},
		{" name@example.org ", "mailto:name@example.org"},
		{"name@example.org/pfad", "https://name@example.org/pfad"},
		{"mailto:name@example.org", "mailto:name@example.org"},
		{"mumble://example.org", "mumble://example.org"},
		{"steam://run/440", "steam://run/440"},
		{"javascript:alert(1)", "javascript:alert(1)"},
		{"data:text/html,x", "data:text/html,x"},
		{"file:///etc/passwd", "file:///etc/passwd"},
	} {
		if got := linkAddress(c.typed); got != c.want {
			t.Errorf("linkAddress(%q) = %q, want %q", c.typed, got, c.want)
		}
	}
}

// The line below the address: an error for kinds Murmel does not open,
// the finished address where it differs from the typed one, a note on
// links that start another app, the clipboard as source; else nothing.
func TestLinkHint(t *testing.T) {
	bad := i18n.Tr("Murmel cannot open this kind of address. Allowed: http, https, mumble, mailto, steam.")
	asks := i18n.Tr("Opens another app - Murmel asks before opening it.")
	clip := i18n.Tr("From the clipboard")
	for _, c := range []struct {
		typed   string
		clip    bool
		want    string
		wantErr bool
	}{
		{"", false, "", false},
		{"https://example.org", false, "", false},
		{"https://example.org", true, clip, false},
		{"example.org", false, "https://example.org", false},
		{"example.org:443", false, "https://example.org:443", false},
		{"name@example.org", false, "mailto:name@example.org", false},
		{"steam://run/440", false, asks, false},
		{"STEAM://run/440", false, asks, false},
		{"javascript:alert(1)", false, bad, true},
		{"JavaScript:alert(1)", false, bad, true},
		{"data:text/html,x", false, bad, true},
		{"file:///etc/passwd", false, bad, true},
	} {
		got, isErr := linkHint(c.typed, c.clip)
		if isErr != c.wantErr || !strings.Contains(got, c.want) || c.want == "" && got != "" {
			t.Errorf("linkHint(%q, clipboard %v) = %q (error %v), want %q (error %v)", c.typed, c.clip, got, isErr, c.want, c.wantErr)
		}
	}
}

// The shortcuts window lists the editor's shortcuts in the order of the
// context menu, bold and italic first, the line break in a list item, the
// table and the menu last, each once, without "…".
func TestShortcutsFollowTheMenu(t *testing.T) {
	var got []string
	for _, s := range Shortcuts() {
		got = append(got, s.Title+"="+s.Accel)
	}
	want := []string{
		"Bold=<Control>b", "Italic=<Control>i", "Underline=<Control>u", "Cut=<Control>x", "Copy=<Control>c", "Paste=<Control>v",
		"Paste Without Formatting=<Shift><Control>v", "Delete=Delete", "Select All=<Control>a",
		"Insert Emoji=<Control>period", "Undo=<Control>z", "Redo=<Shift><Control>z <Control>y",
		"Insert Link=<Control>k", "Heading=<Shift><Control>h", "Bullet List=<Shift><Control>l",
		"Numbered List=<Shift><Control>n", "Remove Formatting=<Control>m", "Insert Table=<Shift><Control>t", "Go into the table at the cursor=Tab",
		"Open the context menu=Menu <Shift>F10",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("shortcuts:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
