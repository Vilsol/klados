package boot

import (
	"cmp"
	"strings"

	"golang.org/x/text/language"
)

// Locale is the user's language as a BCP 47 tag, as the environment says it
// (LANG=lv_LV.UTF-8), and English when it says none. klados itself is in English;
// the templates of plugins may be in others, and write numbers by it.
func Locale(env func(name string) string) string {
	name, _, _ := strings.Cut(cmp.Or(env("LC_ALL"), env("LC_MESSAGES"), env("LANG")), ".")
	name, _, _ = strings.Cut(name, "@")
	tag, err := language.Parse(name)
	if err != nil || tag == language.Und {
		return "en"
	}
	return tag.String()
}
