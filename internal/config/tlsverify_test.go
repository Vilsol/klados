package config

import (
	"encoding/json"
	"testing"

	"github.com/MarvinJWendt/testza"
)

func TestSplitSkipTLSVerify(t *testing.T) {
	cases := map[string]struct {
		file   string
		did    TLSNotice
		want   string
		notice *TLSNotice
	}{
		"for those of now": {
			`{"schemaVersion":1,"insecureSkipTLSVerify":true,"clusters":{"k1":{"readOnly":true,"later":1},"k3":{"displayName":"C"}}}`,
			TLSNotice{Kept: []string{"k1", "k2"}},
			`{"k1":{"readOnly":true,"later":1,"insecureSkipTLSVerify":true},"k2":{"insecureSkipTLSVerify":true},"k3":{"displayName":"C"}}`,
			&TLSNotice{Kept: []string{"k1", "k2"}},
		},
		"its own value stays": {
			`{"schemaVersion":1,"insecureSkipTLSVerify":true,"clusters":{"k1":{"insecureSkipTLSVerify":false},"k2":{"insecureSkipTLSVerify":true}}}`,
			TLSNotice{Kept: []string{"k1", "k2"}},
			`{"k1":{"insecureSkipTLSVerify":false},"k2":{"insecureSkipTLSVerify":true}}`,
			&TLSNotice{Kept: []string{"k2"}},
		},
		"for none": {
			`{"schemaVersion":1,"insecureSkipTLSVerify":true,"clusters":{"k1":{"readOnly":true}}}`,
			TLSNotice{}, `{"k1":{"readOnly":true}}`, nil,
		},
		"a kubeconfig that nothing is known of": {
			`{"schemaVersion":1,"insecureSkipTLSVerify":true,"clusters":{}}`,
			TLSNotice{Unread: []string{"/a"}}, ``, &TLSNotice{Unread: []string{"/a"}},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cfg, path := loadFile(t, []byte(c.file))
			testza.AssertNoError(t, cfg.SplitSkipTLSVerify(c.did))
			file := members(t, fileBytes(t, path))
			_, there := file["insecureSkipTLSVerify"]
			testza.AssertFalse(t, there)
			if c.want == "" {
				testza.AssertNil(t, file["clusters"])
			} else {
				sameJSON(t, json.RawMessage(c.want), file["clusters"])
			}
			testza.AssertEqual(t, c.notice, cfg.TLSNotice)
		})
	}
}

// It takes protection away, so a client that lies over config.json may only
// switch it off.
func TestLayered_NeverSkipsTLSVerifyByItself(t *testing.T) {
	const path = skipTLSVerify
	yes, no := json.RawMessage("true"), json.RawMessage("false")
	l, cfg, _ := layered(t, `{"schemaVersion":1,"clusters":{"home":{"insecureSkipTLSVerify":true},"lab":{"insecureSkipTLSVerify":true},"prod":{"readOnly":true}}}`, Overlay{
		"home": {path: no}, "prod": {path: yes}, "new": {path: yes}, "": {path: yes},
	})
	testza.AssertEqual(t, map[string]bool{"lab": true}, cfg.SkipsTLSVerify())
	testza.AssertEqual(t, Value{Now: no, File: yes, Own: true}, l.Get("home", path))
	testza.AssertTrue(t, l.Get("prod", path).Locked)
	testza.AssertFalse(t, l.Get("prod", path).Own)

	for _, id := range []string{"prod", "new", ""} {
		for _, v := range []any{true, "true", 1} {
			testza.AssertNotNil(t, l.Set(id, path, v), "%s: %v", id, v)
		}
		testza.AssertNoError(t, l.Set(id, path, nil))
	}
	for _, other := range []string{"InsecureSkipTLSVerify", "insecureskiptlsverify", path + "/x"} {
		testza.AssertNotNil(t, l.Set("prod", other, true), other)
	}
	testza.AssertNotNil(t, l.Set("", "clusters/prod/"+path, true))
	testza.AssertEqual(t, map[string]bool{"lab": true}, cfg.SkipsTLSVerify())

	testza.AssertNoError(t, l.Set("home", path, true))
	testza.AssertFalse(t, l.Get("home", path).Own, "as in config.json")
	testza.AssertNoError(t, l.Set("lab", path, nil))
	testza.AssertEqual(t, map[string]bool{"home": true}, cfg.SkipsTLSVerify())
	testza.AssertNoError(t, l.Reset("lab", path))
	testza.AssertEqual(t, map[string]bool{"home": true, "lab": true}, cfg.SkipsTLSVerify())
}
