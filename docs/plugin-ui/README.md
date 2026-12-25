# Plugin UI

What a plugin of klados draws, it draws with templates: YAML files that say which
values stand where. klados evaluates them, and the web app and the native client draw
them with their own components.

- [Your first plugin](first-plugin.md): from nothing to an installed plugin, in steps.
- [Templates and slots](templates.md): the fields of a file, and where it can go.
- [Blocks](blocks.md), [values](values.md), [inputs](inputs.md) and
  [actions](actions.md): each with its fields, defaults, since when, and an example
  with what it tells the user.
- [Data, views, dialogs and other parts](shapes.md).
- [Functions](functions.md) of expressions.
- [Test cases](test-cases.md): what a case can say that a template reads.
- [Gallery](gallery.md): whole templates and what they show, case by case.

Whole plugins to read: [`plugin-argocd`](../../examples/plugin-argocd) has a page, a tab, columns,
actions and cases for kinds of its own, and no program;
[`plugin-flux`](../../examples/plugin-flux) has the same for six kinds at once, with a page of
all that failed, whatever its kind;
[`plugin-node-annotator`](../../examples/plugin-node-annotator) has something in every slot, and a
Wasm module.

[PLUGIN_UI.md](../PLUGIN_UI.md) is the specification, and
[PLUGIN_ARCHITECTURE.md](../PLUGIN_ARCHITECTURE.md) has the manifest, permissions, the
Wasm module and packages.

## Commands

| | |
|---|---|
| `klados plugin init <dir>` | Writes a plugin that works, with test cases; `--wasm` adds a module in Go |
| `klados plugin check <dir>` | Says all that klados would say of it, with file, line, column and what to do; `--watch`, `--json`, `--strict` |
| `klados plugin preview <dir>` | What its templates show, as text or `--json`; `--serve` draws them in the browser, in every state, and again at every save |
| `klados plugin test <dir>` | Runs the cases beside it; `--update` writes what is expected |
| `klados plugin pack <dir>` | Makes an archive to install or push |

None of them needs a cluster, reads klados' settings or changes an installed plugin.
`check` and `test` end with status 0 when all is well, 1 when something is wrong with
the plugin and 2 when there was nothing to look at.

All pages but this one, the first plugin and the test cases are written by `mise run docs:plugin-ui`
from the schema (`schemas/ui.v1.json`), the specification and the conformance suite;
a test in CI fails when they are behind. Every example in them was loaded and
evaluated on the way.
