package main

import (
	"os"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
)

const (
	mit = "Permission is hereby granted, free of charge, to any person obtaining a copy\nof this software"
	bsd = "Redistribution and use in source and binary forms, with or without\n// modification, are permitted"
	gpl = "                    GNU GENERAL PUBLIC LICENSE\n                       Version 3, 29 June 2007\n"
)

func TestLicencesOf(t *testing.T) {
	own, err := os.ReadFile("../../LICENSE")
	testza.AssertNoError(t, err)
	for text, want := range map[string]string{
		string(own): "Apache-2.0",
		mit:         "MIT",
		bsd:         "BSD-2-Clause",
		bsd + "\n * Neither the name of Google Inc. nor the names of its": "BSD-3-Clause",
		gpl: "GPL",
		"GNU AFFERO GENERAL PUBLIC LICENSE\n   Version 3, 19 November 2007": "AGPL",
		"GNU LESSER GENERAL PUBLIC LICENSE\n   Version 2.1, February 1999":  "LGPL",
		"Server Side Public License\nVERSION 1, OCTOBER 16, 2018":           "SSPL",
		"Mozilla Public License Version 2.0\n\n1.12. \"Secondary License\" means either the GNU General Public License, Version 2.0, the GNU Lesser General Public License, Version 2.1, the GNU Affero General Public License, Version 3.0, or any later versions of those licenses.": "MPL-2.0",
		mit + gpl:             "GPL MIT",
		"All rights reserved": "",
	} {
		testza.AssertEqual(t, want, strings.Join(licencesOf(text), " "), text[:min(len(text), 60)])
	}
}

func TestCheck(t *testing.T) {
	t.Chdir("../..")
	for _, c := range []struct {
		component
		wrong string
	}{
		{component{Name: "a", License: "MIT", Texts: []string{mit}}, ""},
		{component{Name: "a", Texts: []string{mit}}, ""},
		{component{Name: "a", License: "Apache-2.0"}, ""},
		{component{Name: "a", License: "MIT"}, "a 1.0: says MIT and has no text of it"},
		{component{Name: "a"}, "a 1.0: no licence"},
		{component{Name: "a", License: "GPL-3.0-only"}, "a 1.0: its licence does not go with Apache-2.0, or nobody has looked: GPL-3.0-only"},
		{component{Name: "a", License: "MIT", Texts: []string{mit, gpl}}, "a 1.0: its licence does not go with Apache-2.0, or nobody has looked: GPL"},
		{component{Name: "a", License: "SEE LICENSE IN EULA"}, "a 1.0: its licence does not go with Apache-2.0, or nobody has looked: SEE"},
	} {
		c.Version = "1.0"
		err := c.check("the text")
		if c.wrong == "" {
			testza.AssertNoError(t, err)
			testza.AssertNotEqual(t, 0, len(c.Texts))
			testza.AssertNotEqual(t, "", c.License)
		} else if testza.AssertNotNil(t, err); err != nil {
			testza.AssertEqual(t, c.wrong, err.Error())
		}
	}
}
