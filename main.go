package main

import (
	"embed"
	"os"

	"github.com/sasha-s/go-deadlock"

	"github.com/Vilsol/klados/cmd"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	deadlock.Opts.Disable = os.Getenv("KLADOS_DEADLOCK_DETECT") != "1"
	cmd.Execute(assets)
}
