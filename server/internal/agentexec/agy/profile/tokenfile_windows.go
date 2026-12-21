package profile

import "os"

// readNoFollow is a plain read on Windows; ReadPrivateFile's look before and check after the open stand in for it.
const readNoFollow = os.O_RDONLY
