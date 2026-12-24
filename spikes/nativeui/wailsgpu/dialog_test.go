package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Two of the gaps that klados patches in go-gui: a dialog without a name, and the
// password of a password field on the accessibility bus.
func TestHeadless_DialogNameAndPassword(t *testing.T) {
	open := fluidui.NewProperty(true)
	secret := fluidui.NewProperty("hunter2")
	token := fluidui.Input().ID("token").AccessibleName("Token").BindValue(secret)
	token.Widget.Password = true
	r := newRig(t, fluidui.FlexColumn(
		fluidui.Dialog(token).ID("ask").Title("Token needed").BindOpen(open),
	))
	r.find(fluidui.AccessibilityDialog, "Token needed")
	n := r.find(fluidui.AccessibilityTextField, "Token")
	if n.Text == nil || !n.Text.Protected || strings.Contains(fmt.Sprintf("%+v", n.Text), "hunter2") {
		t.Fatalf("the tree has %+v", n.Text)
	}
}
