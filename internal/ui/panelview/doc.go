// Package panelview is what a renderer of UI templates (docs/PLUGIN_UI.md) in
// this process needs besides drawing: the model as typed nodes, which of them
// an update changed, what the user chose in a panel, the order of its tables,
// its actions from the click to the news of how they ended, and the renderer's
// own formatting. It is to internal/native/widgets/tmpl what the .ts files are to
// the components of frontend/src/lib/plugins/ui, and decides as they do
// (PLUGIN_UI.md 4.13, 4.14, 4.16).
//
// The host evaluates a template to a model, bounded and with every link judged.
// This package trusts none of that: what does not have the type that the schema
// gives it is left out, and what is not known is an element of its own type
// without a V.
package panelview
