package main

import (
	"fmt"
	"io"
	"os"

	"github.com/sirin-interact/burrow/internal/platform/buildinfo"
)

const (
	exitOK     = 0
	exitFailed = 1
)

const usage = `Burrow is a Minecraft proxy that will run Velocity plugins. It cannot accept players yet.

  --help      show this text
  --version   show the version
`

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, out, problems io.Writer) int {
	if len(args) == 1 {
		switch args[0] {
		case "--help":
			fmt.Fprint(out, usage)
			return exitOK
		case "--version":
			fmt.Fprintf(out, "burrow %s\n", buildinfo.String())
			return exitOK
		}
	}
	fmt.Fprint(problems, usage)
	return exitFailed
}
