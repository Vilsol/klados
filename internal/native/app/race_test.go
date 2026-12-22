//go:build race

package app

// manyPods is a big cluster. The race detector would take minutes for as many
// as there are without it.
const manyPods = 5_000
