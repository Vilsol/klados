package boot

import (
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestLocale(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{nil, "en"}, {map[string]string{"LANG": "lv_LV.UTF-8"}, "lv-LV"}, {map[string]string{"LANG": "lv_LV", "LC_ALL": "C.UTF-8"}, "en"}, {map[string]string{"LANG": "de_DE@euro", "LC_MESSAGES": "pt_BR.UTF-8"}, "pt-BR"},
		{map[string]string{"LANG": "de_DE@euro"}, "de-DE"}, {map[string]string{"LANG": "POSIX"}, "en"}, {map[string]string{"LANG": "../x"}, "en"},
	} {
		testza.AssertEqual(t, c.want, Locale(func(name string) string { return c.env[name] }), c.env)
	}
}
