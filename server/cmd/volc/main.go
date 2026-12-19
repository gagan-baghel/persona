//persona:layer application
package main

import (
	"context"
	"log"

	"github.com/nwverse/persona/server/extensions/volc"
)

func main() {
	if err := volc.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
