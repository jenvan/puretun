package main

import (
	_ "embed"
	"os"

	"github.com/jenvan/puretun/cmd/puretun/cmd"
)

//go:embed config.default.yaml
var defaultConfig []byte

func main() {
	if err := cmd.Execute(defaultConfig); err != nil {
		os.Exit(1)
	}
}
