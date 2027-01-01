// mem1 is a local memory of short posts, shared by you and your agents.
package main

import (
	"os"

	"github.com/gustavofsantos/mem1/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
