//persona:layer application
package main

import (
	"context"
	"log"

	"github.com/nwverse/persona/server/extensions/briefing"
)

func main() {
	if err := briefing.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
