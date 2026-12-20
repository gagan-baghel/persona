package exttools

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/proto"
)

// CatalogDigest fingerprints the visible list before runtime-specific folding.
// Canonicalize raw schemas without rounding numeric constraints through float64.
// Every discovery pass asks for it, mostly of a list it already digested: a digest is kept by an exact key of every
// field it reads (catalogKey), so an unchanged list is never parsed again and any change to a tool is a new key
// (#34657).
func CatalogDigest(tools []proto.Tool) (string, error) {
	key := catalogKey(tools)
	if digest, ok := catalogDigests.get(key); ok {
		return digest, nil
	}
	digest, err := catalogDigest(tools)
	if err != nil {
		return "", err
	}
	catalogDigests.put(key, digest)
	return digest, nil
}

// catalogDigestsMost bounds the kept digests: one per visible list a discovery asked for lately (each kind of
// session sees its own), all dropped once it is reached.
const catalogDigestsMost = 64

// digestBook is the kept digests by catalogKey.
type digestBook struct {
	mu sync.Mutex
	m  map[[sha256.Size]byte]string
}

var catalogDigests digestBook

func (b *digestBook) get(key [sha256.Size]byte) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	digest, ok := b.m[key]
	return digest, ok
}

func (b *digestBook) put(key [sha256.Size]byte, digest string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil || len(b.m) >= catalogDigestsMost {
		b.m = make(map[[sha256.Size]byte]string, catalogDigestsMost)
	}
	b.m[key] = digest
}

// catalogKey hashes every field of every tool, in order, each length-prefixed so no two lists share a key. A new
// proto.Tool field must be added here (TestCatalogKeyCoversEveryToolField).
func catalogKey(tools []proto.Tool) [sha256.Size]byte {
	h := sha256.New()
	var n [8]byte
	size := func(v int) {
		binary.LittleEndian.PutUint64(n[:], uint64(v))
		h.Write(n[:])
	}
	text := func(v string) {
		size(len(v))
		io.WriteString(h, v)
	}
	size(len(tools))
	for i := range tools {
		tool := &tools[i]
		text(tool.Name)
		text(tool.Description)
		size(len(tool.InputSchema))
		h.Write(tool.InputSchema)
		size(len(tool.Shell))
		for _, word := range tool.Shell {
			text(word)
		}
		var flags byte
		for bit, on := range []bool{tool.DeferLoading, tool.PinnedLoading, tool.WorkGuideTool} {
			if on {
				flags |= 1 << bit
			}
		}
		h.Write([]byte{flags})
	}
	var key [sha256.Size]byte
	h.Sum(key[:0])
	return key
}

// catalogDigest is CatalogDigest worked out.
func catalogDigest(tools []proto.Tool) (string, error) {
	definitions := make([]string, 0, len(tools))
	for _, tool := range tools {
		prefix := ""
		input := bytes.TrimSpace(tool.InputSchema)
		switch {
		case len(input) == 0:
			tool.InputSchema = nil
		case !json.Valid(input):
			// Keep malformed definitions distinct from valid JSON and from one another.
			prefix = "invalid:" + hex.EncodeToString(tool.InputSchema) + ":"
			tool.InputSchema = nil
		default:
			var schema any
			decoder := json.NewDecoder(bytes.NewReader(input))
			decoder.UseNumber()
			if err := decoder.Decode(&schema); err != nil {
				return "", err
			}
			raw, err := json.Marshal(schema)
			if err != nil {
				return "", err
			}
			tool.InputSchema = raw
		}
		definition, err := json.Marshal(tool)
		if err != nil {
			return "", err
		}
		definitions = append(definitions, prefix+string(definition))
	}
	slices.Sort(definitions)
	h := sha256.New()
	for _, definition := range definitions {
		h.Write([]byte(definition))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// WireTools isolates a malformed extension schema so it cannot prevent JSON
// serialization of the rest of the catalog. Never edit the shared definitions.
func WireTools(tools []proto.Tool) []proto.Tool {
	var out []proto.Tool
	for i, tool := range tools {
		if len(tool.InputSchema) > 0 && !json.Valid(tool.InputSchema) {
			if out == nil {
				out = make([]proto.Tool, 0, len(tools))
				out = append(out, tools[:i]...)
			}
			if len(bytes.TrimSpace(tool.InputSchema)) != 0 {
				continue
			}
			tool.InputSchema = nil
		}
		if out != nil {
			out = append(out, tool)
		}
	}
	if out == nil {
		return tools
	}
	return out
}
