//persona:layer application
package main

import (
	"context"
	"log"

	"github.com/nwverse/persona/server/extensions/knowledge-history"
)

func main() {
	if err := kbhistory.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
