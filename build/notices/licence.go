package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// fits are the licences of what may be in a program that is handed out under
// Apache-2.0. All ask for no more than their text, which the notices have, and
// MPL-2.0 for the source code, which the notices name. Everything else fails:
// add to it only what somebody has read.
var fits = []string{
	"0BSD", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "BSL-1.0", "CC0-1.0",
	"ISC", "MIT", "MPL-2.0", "OFL-1.1", "Unlicense", "Zlib",
}

// exceptions are licences that somebody looked into, by component and licence,
// with what came of it. Their texts are in the notices all the same.
var exceptions = map[string]string{
	"github.com/opencontainers/go-digest CC-BY-SA": "CC-BY-SA is for its documentation, which is not in here",
}

// marks tell licences by words of their texts, which plain has made comparable.
var marks = []struct {
	id    string
	words *regexp.Regexp
}{
	{"AGPL", regexp.MustCompile(`gnu affero general public license version \d`)},
	{"LGPL", regexp.MustCompile(`gnu (lesser|library) general public license version \d`)},
	{"GPL", regexp.MustCompile(`gnu general public license (version \d|as published)`)},
	{"SSPL", regexp.MustCompile(`server side public license`)},
	{"BUSL", regexp.MustCompile(`business source license`)},
	{"Elastic", regexp.MustCompile(`elastic license`)},
	{"Commons-Clause", regexp.MustCompile(`commons clause`)},
	{"CC-BY-NC", regexp.MustCompile(`creative commons attribution non ?commercial`)},
	{"CC-BY-SA", regexp.MustCompile(`creative commons attribution share ?alike`)},
	{"JSON", regexp.MustCompile(`shall be used for good not evil`)},
	{"EPL", regexp.MustCompile(`eclipse public license`)},
	{"CDDL", regexp.MustCompile(`common development and distribution license`)},

	{"Apache-2.0", regexp.MustCompile(`apache license version 2 0`)},
	{"BSD-3-Clause", regexp.MustCompile(`redistribution and use in source and binary forms .*(neither the names? |names of its contributors may|may not be used to endorse)`)},
	{"BSD-2-Clause", regexp.MustCompile(`redistribution and use in source and binary forms`)},
	{"BSL-1.0", regexp.MustCompile(`boost software license version 1 0`)},
	{"CC0-1.0", regexp.MustCompile(`cc0 1 0 universal`)},
	{"ISC", regexp.MustCompile(`permission to use copy modify and (or )?distribute this software for any purpose with or without fee`)},
	{"MIT", regexp.MustCompile(`permission is hereby granted free of charge to any person obtaining a copy`)},
	{"MPL-2.0", regexp.MustCompile(`mozilla public license version 2 0`)},
	{"OFL-1.1", regexp.MustCompile(`sil open font license version 1 1`)},
	{"Unlicense", regexp.MustCompile(`free and unencumbered software released into the public domain`)},
	{"Zlib", regexp.MustCompile(`in no event will the authors be held liable for any damages arising from the use of this software permission is granted to anyone`)},
}

var (
	notWord = regexp.MustCompile(`[^a-z0-9]+`)
	// MPL-2.0 names licences that its own may be exchanged for.
	secondary = regexp.MustCompile(`secondary license means either the gnu general public license .{0,200} any later versions of those licenses`)
)

func plain(text string) string {
	return secondary.ReplaceAllString(notWord.ReplaceAllString(strings.ToLower(text), " "), "")
}

// licencesOf are the SPDX names of the licences in text.
func licencesOf(text string) []string {
	text = plain(text)
	var out []string
	for _, m := range marks {
		if m.words.MatchString(text) && (m.id != "BSD-2-Clause" || !slices.Contains(out, "BSD-3-Clause")) {
			out = append(out, m.id)
		}
	}
	return out
}

var spdxID = regexp.MustCompile(`[A-Za-z0-9.+-]+`)

// check fills in what the component does not say itself and is an error if its
// licence is not known to fit. ownText is klados' LICENSE, of Apache-2.0.
func (c *component) check(ownText string) error {
	fail := func(why string) error { return fmt.Errorf("%s %s: %s", c.Name, c.Version, why) }

	var ids []string
	for _, t := range c.Texts {
		ids = append(ids, licencesOf(t)...)
	}
	if c.License == "" {
		slices.Sort(ids)
		ids = slices.Compact(ids)
		c.License = strings.Join(ids, " AND ")
	} else {
		for _, id := range spdxID.FindAllString(c.License, -1) {
			if id != "AND" && id != "OR" && id != "WITH" {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return fail("no licence")
	}
	for _, id := range ids {
		if reason, ok := exceptions[c.Name+" "+id]; ok {
			c.Notes = append(c.Notes, reason)
		} else if !slices.Contains(fits, id) {
			return fail("its licence does not go with Apache-2.0, or nobody has looked: " + id)
		}
	}
	if len(c.Texts) > 0 {
		return nil
	}
	for _, id := range ids {
		text, err := os.ReadFile("build/notices/texts/" + strings.ReplaceAll(strings.TrimPrefix(c.Name, "@"), "/", "-") + "-" + id + ".txt")
		switch {
		case err == nil:
			c.Texts = append(c.Texts, string(text))
		case !errors.Is(err, os.ErrNotExist):
			return err
		case id == "Apache-2.0":
			c.Texts = append(c.Texts, ownText)
		default:
			return fail("says " + id + " and has no text of it")
		}
	}
	return nil
}
