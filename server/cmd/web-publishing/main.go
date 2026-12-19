//persona:layer application
package main

import (
	"context"
	"log"

	webpublishing "github.com/nwverse/persona/server/extensions/web-publishing"
)

func main() {
	if err := webpublishing.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
