package app

import (
	"net/http"
	"testing"

	"github.com/MarvinJWendt/testza"
)

// The connection says what is wrong with it, and what can be done.
func TestHeader_Connection(t *testing.T) {
	u, prod := writer(t, two())
	u.misses("button", "Connection…")
	u.click("link", "Connection: connected. What can be done")
	u.sees("dialog", "Connection of prod")
	u.sees("item", "Disconnect, …")
	u.misses("item", "Retry now, …")
	u.press("Escape")
	u.isAt("grid", "Pods")

	prod.Net.Refuse()
	u.click("button", "Connection: unreachable. What can be done")
	u.sees("group", "prod: unreachable. …")
	u.sees("item", "Retry now, …")
	u.types("copy")
	u.press("Enter")
	testza.AssertContains(t, u.desk.clipboard, "prod: unreachable. ")
	prod.Net.Restore()
	u.click("button", "Connection…")
	u.press("Enter")
	u.reads("grid", "Pods", "30 items, Live")
	u.misses("button", "Connection…")

	u.click("link", "Connection: connected. What can be done")
	u.types("disconnect")
	u.press("Enter")
	u.isAt("list", "Clusters")
}

// What goes on is in the header wherever the user is, and that is the way back
// to it.
func TestHeader_WhatGoesOn(t *testing.T) {
	u, prod := writer(t, two())
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	u.press("Ctrl+A", "Delete")
	u.types("30")
	u.press("Enter")
	for range 8 {
		<-held
	}
	u.click("button", "Go on in the background")
	u.misses("dialog", "…")
	u.isAt("grid", "Pods")
	u.click("treeitem", "Deployments")
	u.reads("grid", "Deployments", "…")

	u.check("it asks before all ends with the window", func(u *user) {
		u.press("Ctrl+Q")
		u.sees("dialog", "Quit now?")
		u.press("Escape")
	})
	u.check("narrow", func(u *user) {
		u.client.resize(480, 600)
		u.sees("button", "Deleting 30 objects in prod: 0 of 30…")
		u.sees("text", "Changes clusters")
		u.client.resize(1280, 800)
	})
	u.click("button", "Deleting 30 objects in prod: 0 of 30…")
	u.sees("button", "Stop: begin with no more of them")
	u.click("button", "Go on in the background")
	release()
	u.misses("button", "Deleting 30 objects…")
	u.sees("group", "Deleting 30 objects in prod: 30 done")
}

// What went wrong meanwhile is told, with all of it a click away.
func TestHeader_WhatWentWrongMeanwhile(t *testing.T) {
	u, prod := writer(t, two())
	held, release := prod.Hold(func(r *http.Request) bool { return r.Method == http.MethodDelete })
	u.press("Ctrl+A", "Delete")
	u.types("30")
	u.press("Enter")
	for range 8 {
		<-held
	}
	u.click("button", "Go on in the background")
	prod.Net.Refuse()
	release()
	u.click("button", "Show what happened")
	u.sees("dialog", "…")
	u.isAt("button", "Close")
	u.press("Escape")
	u.misses("dialog", "…")
	prod.Net.Restore()
}
