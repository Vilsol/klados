package sample

import (
	"strings"
	"testing"
)

func TestFormat(t *testing.T) {
	s := Pods(5000)
	if strings.Contains(s, "%!") {
		t.Fatal(s[:2000])
	}
}
