package server

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/MarvinJWendt/testza"

	kladosv1 "github.com/Vilsol/klados/gen/klados/v1"
)

// fakeDesktop records what the shell was asked to do.
type fakeDesktop struct {
	opened    []string
	closed    []string
	suggested string
	// savePath is what the save dialog returns; "" is a cancel.
	savePath string
}

func (f *fakeDesktop) BrowseKubeconfigFile() (string, error) { return "", nil }
func (f *fakeDesktop) BrowseManifestFile() (string, error)   { return "", nil }
func (f *fakeDesktop) BrowsePluginFile() (string, error)     { return "", nil }
func (f *fakeDesktop) OpenURL(string) error                  { return nil }

func (f *fakeDesktop) SaveFile(suggestedName string) (string, error) {
	f.suggested = suggestedName
	return f.savePath, nil
}

func (f *fakeDesktop) OpenPanelWindow(panelID, _ string) error {
	f.opened = append(f.opened, panelID)
	return nil
}

func (f *fakeDesktop) ClosePanelWindow(panelID string) error {
	f.closed = append(f.closed, panelID)
	return nil
}

func TestWindowHandler_ClosePanelWindow_Desktop(t *testing.T) {
	desktop := &fakeDesktop{}
	h := NewWindowHandler(desktop)

	_, err := h.ClosePanelWindow(context.Background(), &kladosv1.WindowClosePanelRequest{
		PanelId: "panel-7",
	})

	testza.AssertNoError(t, err)
	testza.AssertEqual(t, []string{"panel-7"}, desktop.closed)
}

func TestWindowHandler_ClosePanelWindow_ServerMode(t *testing.T) {
	// Server mode has no native windows; the frontend catches Unimplemented
	// and closes the browser window it opened instead.
	h := NewWindowHandler(nil)

	_, err := h.ClosePanelWindow(context.Background(), &kladosv1.WindowClosePanelRequest{
		PanelId: "panel-7",
	})

	testza.AssertNotNil(t, err)
	testza.AssertEqual(t, connect.CodeUnimplemented, connect.CodeOf(err))
}
