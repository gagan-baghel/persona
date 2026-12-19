//persona:layer application
package main

import (
	"context"
	"log"

	weeklyreview "github.com/nwverse/persona/server/extensions/weekly-review"
)

func main() {
	if err := weeklyreview.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
