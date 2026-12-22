package tmpl

import (
	_ "embed"
	"strings"
	"sync"
)

// The bodies of the vocabulary's icons, one a line after its name, drawn with a
// stroke in a square of 24. They are the web app's (TestIcons), from Lucide:
// ISC License, Copyright (c) Lucide Icons and Contributors; those derived from
// Feather: MIT License, Copyright (c) 2013-present Cole Bemis.
//
//go:embed icons.txt
var iconList string

var icons = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for line := range strings.Lines(iconList) {
		name, body, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		out[name] = body
	}
	return out
})
