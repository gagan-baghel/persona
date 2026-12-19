//persona:layer application
package main

import (
	"context"
	"log"

	secondopinion "github.com/nwverse/persona/server/extensions/second-opinion"
)

func main() {
	if err := secondopinion.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
