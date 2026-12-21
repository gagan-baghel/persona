//persona:layer application
package main

import (
	"context"
	"log"

	openaispeech "github.com/nwverse/persona/server/extensions/openai-speech"
)

func main() {
	if err := openaispeech.Run(context.Background(), ""); err != nil {
		log.Fatal(err)
	}
}
