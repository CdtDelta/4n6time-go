package main

import (
	"embed"

	"github.com/cdtdelta/4n6time/internal/app"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if err := app.Run(assets, Version); err != nil {
		println("Error:", err.Error())
	}
}
