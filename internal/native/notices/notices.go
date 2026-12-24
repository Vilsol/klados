// Package notices has the licences of what others made of the native client.
package notices

import "embed"

// build/notices writes the file: before what is handed out is built, and never
// into git.
//
//go:embed all:text
var files embed.FS

// Text is empty in a build without them.
func Text() string {
	text, _ := files.ReadFile("text/third-party-notices.txt")
	return string(text)
}
