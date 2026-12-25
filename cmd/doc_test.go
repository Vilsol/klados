package cmd

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MarvinJWendt/testza"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/Vilsol/klados/internal/testenv"
)

const commandLine = "../docs/COMMAND_LINE.md"

var codeSpan = regexp.MustCompile("`([^`]+)`")

func spans(cell string) (out []string) {
	for _, m := range codeSpan.FindAllStringSubmatch(cell, -1) {
		out = append(out, m[1])
	}
	return out
}

// firstCells are the names in the first column of the table below a heading.
func firstCells(t *testing.T, heading string) (out []string) {
	t.Helper()
	for _, row := range testenv.DocTables(t, commandLine, heading)[0][1:] {
		out = append(out, spans(row[0])...)
	}
	return out
}

func flagsOf(set *pflag.FlagSet) (out []string) {
	set.VisitAll(func(f *pflag.Flag) {
		if f.Name != "help" {
			out = append(out, "--"+f.Name)
		}
	})
	return out
}

func command(root *cobra.Command, name string) *cobra.Command {
	return root.Commands()[slices.IndexFunc(root.Commands(), func(c *cobra.Command) bool { return c.Name() == name })]
}

// docs/COMMAND_LINE.md has every flag of every command, and no other.
func TestCommandLineDoc_Flags(t *testing.T) {
	root := newRoot(embed.FS{})
	same := func(want, got []string, where string) {
		slices.Sort(want)
		slices.Sort(got)
		testza.AssertEqual(t, want, got, where)
	}
	same(flagsOf(root.PersistentFlags()), firstCells(t, "## Every command"), "every command")

	serve := command(root, "serve")
	same(flagsOf(serve.Flags()), firstCells(t, "## klados serve"), "serve")
	for _, row := range testenv.DocTables(t, commandLine, "## klados serve")[0][1:] {
		for _, name := range spans(row[0]) {
			def := serve.Flags().Lookup(strings.TrimPrefix(name, "--")).DefValue
			if def == "" || def == "[]" {
				testza.AssertEqual(t, "none", row[1], name)
			} else {
				testza.AssertEqual(t, "`"+def+"`", row[1], name)
			}
		}
	}

	var said []string
	group := command(root, "plugin")
	for _, row := range testenv.DocTables(t, commandLine, "## klados plugin")[0][1:] {
		name := spans(row[0])[0]
		said = append(said, name)
		same(flagsOf(command(group, name).Flags()), spans(row[2]), "plugin "+name)
	}
	var plugin []string
	for _, c := range group.Commands() {
		plugin = append(plugin, c.Name())
	}
	same(plugin, said, "the plugin commands")

	src, err := os.ReadFile("../internal/native/main.go")
	testza.AssertNoError(t, err)
	var native []string
	for _, m := range regexp.MustCompile(`flag\.[A-Z]\w+\("([a-z-]+)"`).FindAllStringSubmatch(string(src), -1) {
		native = append(native, "--"+m[1])
	}
	same(native, firstCells(t, "## klados-native"), "klados-native")
}

// docs/COMMAND_LINE.md has every environment variable that the code reads.
func TestCommandLineDoc_Environment(t *testing.T) {
	text, err := os.ReadFile(commandLine)
	testza.AssertNoError(t, err)
	said := spans(string(text))
	read := regexp.MustCompile(`(?:Getenv|LookupEnv|\benv)\("([A-Z_]+)"\)|import\.meta\.env\.(VITE_[A-Z_]+)`)
	// Helpers of tests, what builds plugins for them, and a plugin that is one.
	helpers := regexp.MustCompile(`_test\.go$|\.test\.ts$|/(testdata|node_modules|dist|gen|uitest\.go|testenv|readertest|portaltest|budget)(/|$)`)
	found := 0
	for _, dir := range []string{"../main.go", ".", "../internal", "../sdk/go", "../frontend/src"} {
		testza.AssertNoError(t, filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || helpers.MatchString(p) && !strings.HasPrefix(p, "../sdk") {
				if d != nil && d.IsDir() && err == nil {
					return fs.SkipDir
				}
				return err
			}
			if ext := filepath.Ext(p); d.IsDir() || ext != ".go" && ext != ".ts" && ext != ".svelte" {
				return nil
			}
			src, err := os.ReadFile(p)
			for _, m := range read.FindAllStringSubmatch(string(src), -1) {
				name := m[1] + m[2]
				found++
				testza.AssertTrue(t, slices.Contains(said, name), p+" reads "+name+", which "+commandLine+" has not")
			}
			return err
		}))
	}
	testza.AssertGreater(t, found, 15)
}
