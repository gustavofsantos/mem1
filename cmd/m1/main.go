// m1 is the command of mem1, a local memory shared by you and your agents.
package main

import (
	"os"

	"github.com/gustavofsantos/mem1/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
