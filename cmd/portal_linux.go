//go:build linux && !headless

package cmd

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/godbus/dbus/v5"
)

// The XDG desktop portal file chooser runs in the desktop's own portal
// backend, so it needs nothing from this process's GTK or GSettings setup.
// https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.FileChooser.html
const (
	portalBus      = "org.freedesktop.portal.Desktop"
	portalPath     = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalChooser  = "org.freedesktop.portal.FileChooser"
	portalResponse = "org.freedesktop.portal.Request.Response"
)

var errPortalUnavailable = errors.New("no XDG desktop portal file chooser")

type portalFilter struct {
	Name     string
	Patterns []portalPattern
}

type portalPattern struct {
	Kind    uint32 // 0 = glob
	Pattern string
}

func portalOpenFile(title string, filter fileFilter) (string, error) {
	return portalChoose("OpenFile", title, openFileOptions(filter))
}

func openFileOptions(filter fileFilter) map[string]dbus.Variant {
	opts := map[string]dbus.Variant{"modal": dbus.MakeVariant(true)}
	if len(filter.patterns) > 0 {
		f := portalFilter{Name: filter.name}
		for _, p := range filter.patterns {
			f.Patterns = append(f.Patterns, portalPattern{Pattern: p})
		}
		opts["filters"] = dbus.MakeVariant([]portalFilter{f})
	}
	return opts
}

// portalSaveFile leaves confirming an overwrite to the portal backend, which
// asks itself (the GTK, GNOME and KDE backends all do).
func portalSaveFile(title, suggestedName string) (string, error) {
	return portalChoose("SaveFile", title, map[string]dbus.Variant{
		"modal":        dbus.MakeVariant(true),
		"current_name": dbus.MakeVariant(suggestedName),
	})
}

func portalChoose(method, title string, opts map[string]dbus.Variant) (string, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errPortalUnavailable, err)
	}
	defer conn.Close()
	return portalChooseOn(conn, method, title, opts)
}

// portalChooseOn returns the chosen path, "" when the user cancelled, or an
// error wrapping errPortalUnavailable when no file chooser portal exists.
func portalChooseOn(conn *dbus.Conn, method, title string, opts map[string]dbus.Variant) (string, error) {
	obj := conn.Object(portalBus, portalPath)
	if _, err := obj.GetProperty(portalChooser + ".version"); err != nil {
		return "", fmt.Errorf("%w: %w", errPortalUnavailable, err)
	}

	// Subscribe before calling: the portal may answer before the call returns.
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.portal.Request"), dbus.WithMatchMember("Response")); err != nil {
		return "", fmt.Errorf("subscribing to portal responses: %w", err)
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)

	token := "klados_" + strings.ToLower(rand.Text())
	opts["handle_token"] = dbus.MakeVariant(token)
	sender := strings.ReplaceAll(strings.TrimPrefix(conn.Names()[0], ":"), ".", "_")
	expected := dbus.ObjectPath(fmt.Sprintf("/org/freedesktop/portal/desktop/request/%s/%s", sender, token))

	var handle dbus.ObjectPath
	if err := obj.Call(portalChooser+"."+method, 0, "", title, opts).Store(&handle); err != nil {
		return "", fmt.Errorf("portal %s: %w", method, err)
	}

	for sig := range signals {
		if sig.Name != portalResponse || (sig.Path != expected && sig.Path != handle) || len(sig.Body) < 2 {
			continue
		}
		// 1 is a cancel, 2 "ended some other way", which is what the GTK
		// backend sends when the dialog is closed with Escape.
		if code, _ := sig.Body[0].(uint32); code != 0 {
			return "", nil
		}
		results, _ := sig.Body[1].(map[string]dbus.Variant)
		var uris []string
		if v, ok := results["uris"]; ok {
			_ = v.Store(&uris)
		}
		if len(uris) == 0 {
			return "", nil
		}
		u, err := url.Parse(uris[0])
		if err != nil || u.Scheme != "file" {
			return "", fmt.Errorf("portal returned %q, not a local file", uris[0])
		}
		return u.Path, nil
	}
	return "", errors.New("portal connection closed before it answered")
}
