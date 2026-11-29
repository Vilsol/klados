//go:build wasip1

// A guest whose initialisation never returns.
package main

import _ "github.com/Vilsol/klados-plugin-sdk"

func init() {
	for {
	}
}

func main() {}
