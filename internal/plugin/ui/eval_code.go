package ui

import (
	"fmt"
	"hash/crc32"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Long texts (docs/PLUGIN_UI.md, 4.4.7). The model has the beginning of one and
// its size; whoever shows it, or copies it, asks for the whole (Result.Texts).

const (
	// MaxInline bounds a text of a code block in the model, and maxInlineAll
	// those of all of them.
	MaxInline    = 16 << 10
	maxInlineAll = 128 << 10
	// MaxTexts bounds the whole texts kept beside a model.
	MaxTexts = 4 << 20
)

// The sum tells versions of a text apart, and guards against nothing.
var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// longText puts text in b, or its beginning when it is long.
func (ev *ev) longText(b *Block, text string, maxLines int) {
	if len(text) > MaxCodeBytes {
		b.Truncated = true
		text = cutString(text, MaxCodeBytes)
		ev.notice(fmt.Sprintf("A text longer than %d KiB was cut.", MaxCodeBytes>>10))
	}
	if len(text) > MaxInline || ev.inline+len(text) > maxInlineAll {
		b.Truncated = true
		if ev.kept+len(text) <= MaxTexts {
			if ev.texts == nil {
				ev.texts = map[string]string{}
			}
			ev.kept += len(text)
			ev.texts[b.K] = text
			b.Size, b.Lines = len(text), strings.Count(strings.TrimSuffix(text, "\n"), "\n")+1
			b.Sum = strconv.FormatUint(uint64(crc32.Checksum([]byte(text), castagnoli)), 36)
		} else {
			ev.notice(fmt.Sprintf("Texts of more than %d KiB in all are not shown whole.", MaxTexts>>10))
		}
		if text = beginning(text, maxLines, MaxInline); ev.inline+len(text) > maxInlineAll {
			text = ""
		}
	}
	ev.inline += len(text)
	b.Text = ev.out(text)
}

// beginning is the first lines of text, at most n bytes of them.
func beginning(text string, lines, n int) string {
	end := 0
	for ; lines > 0 && end < len(text) && end < n; lines-- {
		i := strings.IndexByte(text[end:], '\n')
		if i < 0 {
			end = len(text)
			break
		}
		end += i + 1
	}
	if end = min(end, n); end == len(text) {
		return text
	}
	for end > 0 && text[end]&0xC0 == 0x80 {
		end--
	}
	return text[:end]
}

var languageByName = map[string]string{
	".yaml": "yaml", ".yml": "yaml", ".json": "json", ".toml": "toml", ".sh": "shell", ".bash": "shell",
	".ini": "ini", ".cfg": "ini", ".properties": "ini", ".env": "ini", ".log": "log", ".txt": "text",
}

var (
	reHeading = regexp.MustCompile(`^\[\[?[a-zA-Z][^\]"',]*\]\]?[ \t\r]*(#.*)?(\n|$)`)
	reShell   = regexp.MustCompile(`(?m)^(if|for|while|case|function|export|source|set -)\b`)
	reToml    = regexp.MustCompile(`(?m)^\[[a-zA-Z]`)
	reYaml    = regexp.MustCompile(`(?m)^[a-zA-Z_-]+:`)
)

// languageOf is the syntax of a text by the end of its name, or by how it looks;
// "" when neither tells.
func languageOf(name, text string) string {
	if l := languageByName[strings.ToLower(path.Ext(name))]; l != "" {
		return l
	}
	text = strings.TrimLeft(text[:min(len(text), MaxInline)], " \t\r\n")
	switch {
	case reHeading.MatchString(text):
		return "toml"
	case strings.HasPrefix(text, "{") || strings.HasPrefix(text, "["):
		return "json"
	case strings.HasPrefix(text, "#!") || reShell.MatchString(text):
		return "shell"
	case reToml.MatchString(text):
		return "toml"
	case reYaml.MatchString(text):
		return "yaml"
	}
	return ""
}
