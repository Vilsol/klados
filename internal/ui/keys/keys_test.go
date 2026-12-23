package keys

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestParse(t *testing.T) {
	for text, want := range map[string]string{
		// As the settings of the web app write them.
		"Control+k": "Ctrl+K", "Control+Shift+N": "Ctrl+Shift+N", "?": "?", "/": "/", "Control+Alt+Meta+x": "Ctrl+Alt+Super+X",
		"Alt+ArrowLeft": "Alt+Left", "Control+PageDown": "Ctrl+PgDn", "Control+ ": "Ctrl+Space", "Control++": "Ctrl++", "+": "+", "Shift+F6": "Shift+F6", "Delete": "Delete",
		// As the help does.
		"Ctrl+K": "Ctrl+K", "Alt+Left": "Alt+Left", "Ctrl+PgDn": "Ctrl+PgDn",
	} {
		c, ok := Parse(text)
		testza.AssertTrue(t, ok, text)
		testza.AssertEqual(t, want, c.String(), text)
	}
	for _, text := range []string{"", "Control+", "Control", "Hyper+k", "Control+Dead", "kk", "Control+ä"} {
		_, ok := Parse(text)
		testza.AssertFalse(t, ok, text)
	}
}

func TestTypes(t *testing.T) {
	for text, want := range map[string]bool{
		"k": true, "?": true, "Backspace": true, "Shift+Delete": true, "Home": true, "Control+a": true, "Control+Shift+z": true, "Control+v": true,
		"Control+k": false, "Alt+a": false, "F2": false, "Escape": false, "Control+Alt+a": false,
	} {
		c, _ := Parse(text)
		testza.AssertEqual(t, want, c.Types(), text)
	}
}

func TestResolve(t *testing.T) {
	all := []Binding{{"palette", "Find", "Ctrl+K"}, {"sidebar", "Sidebar", "Ctrl+B"}, {"search", "Search", "/"}, {"create", "Create", "Ctrl+N or Ctrl+Shift+N"}, {"volume", "Browse", ""}}
	resolve := func(own map[string]string) (keys, problems []string) {
		got := Resolve(all, own)
		for _, r := range got {
			keys, problems = append(keys, r.String()), append(problems, r.Problem)
		}
		return keys, problems
	}

	keys, problems := resolve(nil)
	testza.AssertEqual(t, []string{"Ctrl+K", "Ctrl+B", "/", "Ctrl+N or Ctrl+Shift+N", ""}, keys)
	testza.AssertEqual(t, []string{"", "", "", "", ""}, problems)

	keys, problems = resolve(map[string]string{"palette": "Control+Shift+P", "volume": "Alt+v", "gone": "Control+q", "search": ""})
	testza.AssertEqual(t, []string{"Ctrl+Shift+P", "Ctrl+B", "/", "Ctrl+N or Ctrl+Shift+N", "Alt+V"}, keys)
	testza.AssertEqual(t, []string{"", "", "", "", ""}, problems)

	// What the user chose comes before what klados did.
	keys, problems = resolve(map[string]string{"palette": "Control+b", "volume": "Control+n"})
	testza.AssertEqual(t, []string{"Ctrl+B", "", "/", "Ctrl+Shift+N", "Ctrl+N"}, keys)
	testza.AssertEqual(t, []string{"", "Ctrl+B is that of “Find” now", "", "Ctrl+N is that of “Browse” now", ""}, problems)

	keys, problems = resolve(map[string]string{"palette": "Alt+x", "sidebar": "Alt+x", "create": "Hyper+y", "volume": "Enter"})
	testza.AssertEqual(t, []string{"Alt+X", "Ctrl+B", "/", "Ctrl+N or Ctrl+Shift+N", ""}, keys)
	testza.AssertEqual(t, []string{
		"", "Alt+X is that of “Find” already", "", "Klados does not know the key Hyper+y", "Enter is what lists and buttons need",
	}, problems)
}
