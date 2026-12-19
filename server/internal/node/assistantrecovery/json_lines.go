package assistantrecovery

import (
	"bufio"
	"bytes"
	"io"
	"strings"

	"github.com/nwverse/persona/server/internal/textfmt"
)

// jsonLines scans newline-delimited JSON objects, invoking fn for each line that begins with '{'. It mirrors the node
// root's launcher_models.jsonLines so the Codex catalog parser keeps its exact banner/escape handling. It returns
// io.ErrUnexpectedEOF when no object was consumed.
func jsonLines(r io.Reader, fn func([]byte) (bool, error)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16<<20) // a gateway's whole catalogue arrives on one line
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) > 0 && line[0] != '{' && bytes.IndexByte(line, '{') > 0 {
			line = []byte(strings.TrimSpace(textfmt.StripTerminalEscapes(string(line))))
		}
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		if done, err := fn(line); done || err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
