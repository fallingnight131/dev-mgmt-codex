package main

import (
	"os"

	"github.com/fallingnight131/dev-mgmt-codex/internal/dm"
)

func main() { os.Exit(dm.Main(os.Args[1:], os.Stdin, os.Stdout)) }
