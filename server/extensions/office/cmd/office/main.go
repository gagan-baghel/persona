//persona:layer application
package main

import (
	"context"
	"os"

	"github.com/nwverse/persona/server/extensions/office"
)

func main() {
	os.Exit(office.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
