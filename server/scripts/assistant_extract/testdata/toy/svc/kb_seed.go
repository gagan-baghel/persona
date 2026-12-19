package svc

import "embed"

// kbSeed and kbShelf are embedded: what they name moves with the set, and the lines stay as they are.
//
//go:embed kb_seed.txt
var kbSeed string

//go:embed "kbshelf"
var kbShelf embed.FS
