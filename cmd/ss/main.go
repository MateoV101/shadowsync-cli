package main

import (
	"os"

	"github.com/MateoV101/shadowsync-cli/internal/cli"
)

var version = "dev"

func main() { os.Exit(cli.Main(version, os.Args[1:])) }
