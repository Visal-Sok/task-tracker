// Command tt is a personal task tracker: CLI and stdio MCP server.
package main

import (
	"fmt"
	"os"

	"github.com/Visal-Sok/task-tracker/internal/cli"
)

func main() {
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tt:", err)
		os.Exit(1)
	}
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, cwd))
}
