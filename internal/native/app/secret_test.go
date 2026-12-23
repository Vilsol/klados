package app

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"

	"github.com/Vilsol/klados/internal/realtime/synthetic"
)

// The values of a Secret show when the user asks, for as long as they look, and
// nothing that the window says holds one before.
func TestAUserAtASecret(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	long := strings.Repeat("0123456789abcdef", 1<<16)
	r := openOn(t, synthetic.GVRSecrets, 0)
	r.patch(synthetic.GVRSecrets, map[string]any{"data": nil})
	r.patch(synthetic.GVRSecrets, map[string]any{"data": map[string]any{"empty": "", "key.bin": "/wA=", "long": b64(long), "password": b64("pl4nted\nv4lue")}})
	u := sit(t, r.w)
	u.client = r
	u.click("tab", "Data")

	u.check("nothing before the user asks", func(u *user) {
		u.wait("group", "Data (4 keys)", "there", func(thing) bool { return true })
		testza.AssertNotContains(u, u.outline(), "pl4nted")
	})
	u.check("copied without a look", func(u *user) {
		u.click("button", "Copy value of password")
		u.sees("button", "Copied value of password")
		testza.AssertEqual(u, "pl4nted\nv4lue", u.desk.clipboard)
		testza.AssertNotContains(u, u.outline(), "pl4nted")
	})
	u.check("revealed, and hidden with the keyboard", func(u *user) {
		u.click("button", "Reveal value of password")
		u.sees("text", "pl4nted\nv4lue")
		u.press("Enter")
		u.misses("text", "pl4nted\nv4lue")
		u.sees("button", "Reveal value of password")
	})
	u.check("gone with a look at another tab", func(u *user) {
		u.click("button", "Reveal value of password")
		u.sees("text", "pl4nted\nv4lue")
		u.click("tab", "Overview")
		u.click("tab", "Data")
		u.sees("button", "Reveal value of password")
		testza.AssertNotContains(u, u.outline(), "pl4nted")
	})
	u.check("gone when the Secret changes", func(u *user) {
		u.click("button", "Reveal value of password")
		u.sees("text", "pl4nted\nv4lue")
		r.patch(synthetic.GVRSecrets, map[string]any{"data": map[string]any{"password": b64("another")}})
		u.misses("text", "pl4nted\nv4lue")
		u.click("button", "Reveal value of password")
		u.sees("text", "another")
	})
	u.check("a value that is no text, and an empty one", func(u *user) {
		u.click("button", "Reveal value of key.bin")
		u.sees("text", "ff 00")
		u.click("button", "Copy value of key.bin")
		u.sees("button", "Copied value of key.bin")
		testza.AssertEqual(u, "/wA=", u.desk.clipboard)
		u.click("button", "Reveal value of empty")
		u.sees("text", "(empty)")
	})
	u.check("a value of 1 MiB", func(u *user) {
		u.click("button", "Copy value of long")
		u.sees("button", "Copied value of long")
		testza.AssertTrue(u, u.desk.clipboard == long)
	})
}
