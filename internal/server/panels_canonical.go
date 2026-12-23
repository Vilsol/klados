package server

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/Vilsol/klados/internal/realtime"
)

// canonicalRequest checks what a window says of itself, that it draws a model
// major klados produces, and brings it into the form ShareKey compares.
func canonicalRequest(req realtime.PanelRequest, versions []string) (realtime.PanelRequest, error) {
	if req.Plugin == "" || req.Slot == "" || req.TemplateID == "" || req.Context == "" && !aboutNoCluster(req) {
		return req, realtime.Errorf(realtime.CodeInvalidArgument, "a panel needs a plugin, slot, template id and context")
	}
	major, ok := modelMajor(req.Caps.Model)
	if !ok {
		return req, realtime.Errorf(realtime.CodeInvalidArgument, "caps.model %q is not a model version (model/1.N)", req.Caps.Model)
	}
	var produced []string
	supported := false
	for _, v := range versions {
		if m, ok := modelMajor(v); ok {
			produced = append(produced, v)
			supported = supported || m == major
		}
	}
	if !supported {
		return req, realtime.Errorf(realtime.CodeInvalidArgument,
			"this window draws %s; this klados produces %s", req.Caps.Model, strings.Join(produced, ", "))
	}
	if len(req.Caps.Missing) > realtime.MaxPanelMissing || slices.ContainsFunc(req.Caps.Missing, func(e string) bool { return len(e) > realtime.MaxPanelMissingLen }) {
		return req, realtime.Errorf(realtime.CodeInvalidArgument, "caps.missing takes at most %d entries of %d bytes", realtime.MaxPanelMissing, realtime.MaxPanelMissingLen)
	}
	req.Caps.Missing = sortedSet(req.Caps.Missing)
	var err error
	req.Host, err = canonicalHost(req.Host)
	return req, err
}

// localeTag is the shape of a BCP 47 tag; what the tag means is the
// evaluator's business.
var localeTag = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8}){0,8}$`)

const defaultLocale = "en"

// maxRowKey is the longest key of a row that a window can open.
const maxRowKey = 4 << 10

func canonicalHost(host realtime.PanelHost) (realtime.PanelHost, error) {
	host.Locale = cmp.Or(host.Locale, defaultLocale)
	if !localeTag.MatchString(host.Locale) {
		return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.locale is not a language tag")
	}
	if len(host.Namespaces) > realtime.MaxPanelNamespaces {
		return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.namespaces takes at most %d namespaces", realtime.MaxPanelNamespaces)
	}
	for _, ns := range host.Namespaces {
		if len(validation.IsDNS1123Label(ns)) > 0 {
			return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.namespaces holds a malformed name")
		}
	}
	host.Namespaces = sortedSet(host.Namespaces)
	if len(host.Tabs) > realtime.MaxPanelTabs {
		return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.tabs takes at most %d tabs", realtime.MaxPanelTabs)
	}
	for k, id := range host.Tabs {
		if max(len(k), len(id)) > realtime.MaxPanelTabLen {
			return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.tabs takes at most %d bytes for a block or a tab", realtime.MaxPanelTabLen)
		}
	}
	host.Tabs = maps.Clone(host.Tabs)
	if len(host.Tables) > realtime.MaxPanelTables {
		return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.tables takes at most %d tables", realtime.MaxPanelTables)
	}
	for k, t := range host.Tables {
		if max(len(k), len(t.Sort), len(t.Search)) > realtime.MaxPanelTabLen || slices.ContainsFunc(t.Expanded, func(row string) bool { return len(row) > maxRowKey }) {
			return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.tables takes at most %d bytes for a table, its order or its search, and %d for a row", realtime.MaxPanelTabLen, maxRowKey)
		}
		if t.Offset < 0 || t.Count < 0 || t.Count > realtime.MaxPanelRows || len(t.Expanded) > realtime.MaxPanelRows {
			return host, realtime.Errorf(realtime.CodeInvalidArgument, "host.tables takes at most %d rows of a table", realtime.MaxPanelRows)
		}
	}
	host.Tables = maps.Clone(host.Tables)
	return host, nil
}

// sortedSet is a copy of list, sorted and without repeats.
func sortedSet(list []string) []string { return slices.Compact(slices.Sorted(slices.Values(list))) }

// modelMajor reads the major of "model/<major>.<minor>".
func modelMajor(v string) (int, bool) {
	rest, ok := strings.CutPrefix(v, "model/")
	if !ok {
		return 0, false
	}
	majorText, minorText, ok := strings.Cut(rest, ".")
	if !ok {
		return 0, false
	}
	major, err := strconv.Atoi(majorText)
	if err != nil || major < 1 {
		return 0, false
	}
	if minor, err := strconv.Atoi(minorText); err != nil || minor < 0 {
		return 0, false
	}
	return major, true
}
