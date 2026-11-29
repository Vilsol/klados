//go:build wasip1

// A guest whose initialisation panics.
package main

import _ "github.com/Vilsol/klados-plugin-sdk"

func init() {
	panic("broken plugin")
}

func main() {}
