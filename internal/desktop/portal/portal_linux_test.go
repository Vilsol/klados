package portal

import (
	"errors"
	"fmt"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/godbus/dbus/v5"

	"github.com/Vilsol/klados/internal/desktop/portal/portaltest"
)

func TestPortal_SaveReturnsChosenPath(t *testing.T) {
	addr := portaltest.Bus(t)
	p := &portaltest.Portal{URIs: []string{"file:///home/me/my%20logs/ns-pod-app.log"}}
	portaltest.Serve(t, addr, true, p)

	path, err := chooseOn(portaltest.Connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{
		"current_name": dbus.MakeVariant("ns-pod-app.log"),
	})

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/home/me/my logs/ns-pod-app.log", path)
	testza.AssertEqual(t, []string{"SaveFile"}, p.Seen().Calls)
	var name string
	testza.AssertNoError(t, p.Seen().LastOpts["current_name"].Store(&name))
	testza.AssertEqual(t, "ns-pod-app.log", name)
}

func TestPortal_CancelIsNotAnError(t *testing.T) {
	// 2 is what xdg-desktop-portal-gtk answers when the dialog is closed with Escape.
	for _, code := range []uint32{1, 2} {
		addr := portaltest.Bus(t)
		portaltest.Serve(t, addr, true, &portaltest.Portal{Code: code, URIs: []string{"file:///ignored"}})

		path, err := chooseOn(portaltest.Connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{})

		testza.AssertNoError(t, err, code)
		testza.AssertEqual(t, "", path, code)
	}
}

func TestPortal_OpenSendsFilters(t *testing.T) {
	addr := portaltest.Bus(t)
	p := &portaltest.Portal{URIs: []string{"file:///home/me/config.yaml"}}
	portaltest.Serve(t, addr, true, p)

	opts := openFileOptions(Filter{"YAML files", []string{"*.yaml", "*.yml"}})
	testza.AssertEqual(t, "a(sa(us))", opts["filters"].Signature().String())
	path, err := chooseOn(portaltest.Connect(t, addr), "OpenFile", "Open", opts)

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, "/home/me/config.yaml", path)
	testza.AssertEqual(t, "[[YAML files [[0 *.yaml] [0 *.yml]]]]", fmt.Sprint(p.Seen().LastOpts["filters"].Value()))
}

func TestPortal_UnavailableWithoutService(t *testing.T) {
	addr := portaltest.Bus(t)

	_, err := chooseOn(portaltest.Connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{})

	testza.AssertTrue(t, errors.Is(err, ErrUnavailable), err)
}

func TestPortal_UnavailableWithoutFileChooserBackend(t *testing.T) {
	addr := portaltest.Bus(t)
	p := &portaltest.Portal{}
	portaltest.Serve(t, addr, false, p)

	_, err := chooseOn(portaltest.Connect(t, addr), "SaveFile", "Save", map[string]dbus.Variant{})

	testza.AssertTrue(t, errors.Is(err, ErrUnavailable), err)
	testza.AssertLen(t, p.Seen().Calls, 0)
}
