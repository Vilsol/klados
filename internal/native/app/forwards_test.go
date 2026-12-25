package app

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/go-gui-org/go-gui/gui"

	"github.com/Vilsol/klados/internal/native/look"
	"github.com/Vilsol/klados/internal/realtime/synthetic"
	"github.com/Vilsol/klados/internal/ui/uitest"
)

func (u *user) browsed() string {
	u.Helper()
	var uri string
	u.until("the browser", func() bool {
		select {
		case uri = <-u.desk.opened:
			return true
		default:
			return false
		}
	})
	return uri
}

func fetched(t *testing.T, uri string) string {
	t.Helper()
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Get(uri)
	testza.AssertNoError(t, err)
	defer resp.Body.Close()
	text, _ := io.ReadAll(resp.Body)
	return string(text)
}

func TestForwards_FromAPodWithTheKeyboard(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	first := start(t, m)
	prod := string(first.client.id("prod"))
	first.client.close()
	desktop(t, `{"schemaVersion":1,"portForwards":{"`+prod+`":[{"id":"theirs","namespace":"ns-000","resource":"db-0","targetKind":"pod","targetName":"db-0","localPort":15432,"remotePort":5432,"enabled":true}]}}`)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	testza.AssertNoError(t, err)
	defer taken.Close()
	port := strconv.Itoa(taken.Addr().(*net.TCPAddr).Port)

	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Home", "Enter")
	u.sees("button", "Forward Port")
	u.press("Ctrl+K")
	u.types("forward port")
	u.press("Enter")
	u.sees("dialog", "Forward a port of Pod pod-0000029")
	u.isAt("textbox", "Its port")
	u.sees("button", "Port 8080 http app") // which it suggests, and does not write where somebody types
	u.types("99999")
	u.sees("group", "A port is a number from 1 to 65535")
	u.press("Ctrl+A", "Backspace")
	u.types("8080")
	u.press("Tab")
	u.isAt("textbox", "Port on this computer")
	u.types(port)
	u.press("Ctrl+Enter")
	u.sees("group", "local port "+port+" is not available: another port-forward of this klados has it")
	u.press("Ctrl+A", "Backspace", "Tab")
	u.isAt("textbox", "Listens on")
	u.types("0.0.0.0")
	u.press("Ctrl+Enter")
	u.sees("group", "Everybody who can reach this computer over a network…")
	u.isAt("button", "Back")
	u.press("Enter")
	u.press("Ctrl+A", "Backspace", "Ctrl+Enter")
	u.misses("dialog", "Forward a port of Pod pod-0000029")
	uri := u.browsed()
	testza.AssertTrue(t, strings.HasPrefix(uri, "http://localhost:"), uri)
	testza.AssertEqual(t, "Hello from pod-0000029, port 8080: /\n", fetched(t, uri))
	u.sees("treeitem", fmt.Sprintf("%s  →  Pod pod-0000029:8080, active", strings.TrimPrefix(uri, "http://localhost:")))

	u.press("Alt+P")
	u.isAt("list", "Port Forwards")
	u.reads("item", "Pod pod-0000029:8080", "active")
	u.reads("item", "Pod db-0:5432", "of the desktop app")
	u.press("Enter")
	u.types("stop")
	u.press("Enter")
	u.reads("item", "Pod pod-0000029:8080", "stopped")
	_, err = net.Dial("tcp", strings.TrimPrefix(uri, "http://"))
	testza.AssertNotNil(t, err)
	u.press("Enter")
	u.types("start")
	u.press("Enter")
	u.reads("item", "Pod pod-0000029:8080", "active")

	// The next run has it, and leaves it alone.
	u.client.close()
	u = start(t, m)
	u.reads("grid", "Pods", "Live")
	u.press("Alt+P")
	u.reads("item", "Pod pod-0000029:8080", "stopped")
	u.press("Down", "Enter")
	u.types("make one")
	u.press("Enter")
	u.sees("dialog", "Forward a port of Pod db-0")
	u.press("Escape")
	u.press("Up", "Delete")
	u.misses("item", "Pod pod-0000029:8080")
}

func TestForwards_WhatBecomesOfThem(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Home", "Enter")
	u.click("button", "Forward Port")
	u.isAt("textbox", "Its port")
	u.sees("button", "Port 8080 http app") // which it suggests
	u.press("Ctrl+A", "Backspace")
	u.types("80")
	u.press("Enter")
	uri := u.browsed()

	// An outage: it is there again after it.
	m.Clusters["prod"].Net.Refuse()
	u.sees("button", "Connection: unreachable. What can be done")
	m.Clusters["prod"].Net.Restore()
	u.misses("button", "Connection: unreachable. What can be done")
	u.press("Alt+P")
	u.reads("item", "Pod pod-0000029:80", "active")
	u.until("an answer", func() bool {
		c, err := net.Dial("tcp", strings.TrimPrefix(uri, "http://"))
		if err == nil {
			_ = c.Close()
		}
		return err == nil
	})

	// Its pod is gone, and no other has the name.
	testza.AssertNoError(t, m.Clusters["prod"].API.Delete(synthetic.GVRPods, 29))
	m.Clusters["prod"].Net.Refuse()
	m.Clusters["prod"].Net.Restore()
	u.reads("item", "Pod pod-0000029:80", "target gone")
	u.sees("group", "The port-forward of Pod pod-0000029:80 ended…")
}

func TestForwards_NotInAClientThatOnlyReads(t *testing.T) {
	m := uitest.New(t, two())
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Home", "Enter")
	u.reads("button", "Forward Port", "need --allow-writes")
	u.click("treeitem", "Port Forwards")
	u.reads("button", "Forward a port", "need --allow-writes")
}

func TestShots_Forwards(t *testing.T) {
	if os.Getenv("NATIVE_SCREENSHOTS") == "" {
		t.Skip("NATIVE_SCREENSHOTS says where to")
	}
	t.Cleanup(func() { gui.SetTheme(look.ThemeDark) })
	m := uitest.New(t, two())
	m.AllowWrites = true
	first := start(t, m)
	prod := string(first.client.id("prod"))
	first.client.close()
	settings(t, `{"schemaVersion":1,"theme":"dark","portForwards":{"`+prod+`":[{"id":"theirs","namespace":"ns-000","resource":"db-0","targetKind":"pod","targetName":"db-0","localPort":15432,"remotePort":5432,"enabled":true}]}}`)
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Home", "Enter")
	u.click("button", "Forward Port")
	u.isAt("textbox", "Its port")
	u.sees("button", "Port 8080 http app") // which it suggests
	u.client.shot("forward-dialog-dark", 1)
	u.press("Ctrl+A", "Backspace")
	u.types("80")
	u.press("Enter")
	u.browsed()
	u.press("Alt+P")
	u.reads("item", "Pod pod-0000029:80", "active")
	u.client.shot("forwards-dark", 1)
	testza.AssertNoError(t, u.client.b.SaveSetting("", "theme", "light"))
	testza.AssertNoError(t, u.client.b.SaveSetting("", "fontSize", 24))
	u.client.dress(u.w)
	u.client.shot("forwards-light-150", 1)
	u.client.resize(560, 700)
	u.client.shot("forwards-light-150-narrow", 1)
}

// klados connects the cluster anew with what changed, and says what ended with that.
func TestForwards_EndWithAnotherKubeconfig(t *testing.T) {
	m := uitest.New(t, two())
	m.AllowWrites = true
	u := start(t, m)
	u.click("item", "prod")
	u.reads("grid", "Pods", "Live")
	u.press("Home", "Enter")
	u.click("button", "Forward Port")
	u.isAt("textbox", "Its port")
	u.sees("button", "Port 8080 http app") // which it suggests
	u.press("Enter")
	u.browsed()
	u.press("Alt+P")
	u.reads("item", "Pod pod-0000029:8080", "active")
	testza.AssertNotContains(t, u.outline(), "ended")

	data, err := os.ReadFile(m.Kubeconfig)
	testza.AssertNoError(t, err)
	changed := strings.ReplaceAll(string(data), "user: {}", "user: {token: another}")
	testza.AssertNotEqual(t, string(data), changed)
	testza.AssertNoError(t, os.WriteFile(m.Kubeconfig, []byte(changed), 0o600))
	u.reads("item", "Pod pod-0000029:8080", "stopped")
	u.reads("item", "Pod pod-0000029:8080", "The kubeconfig of its cluster changed. Start it again when you need it.")
	u.sees("group", "The port-forward of Pod pod-0000029:8080 ended…")
	u.click("button", "Start: Pod pod-0000029:8080")
	u.reads("item", "Pod pod-0000029:8080", "active")
	u.click("button", "Stop: Pod pod-0000029:8080")
	u.reads("item", "Pod pod-0000029:8080", "stopped")
	testza.AssertNotContains(t, u.outline(), "The kubeconfig of its cluster changed. Start it again when you need it.  ·", "the user stopped it")
}
