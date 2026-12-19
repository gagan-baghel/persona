package storage

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/extension"
)

type Seed struct {
	grant *extension.StoragePermission
	state State
}

func NewSeed(grant *extension.StoragePermission) *Seed {
	return &Seed{grant: grant, state: NewState()}
}

func (seed *Seed) Put(key string, data []byte) error {
	if !seed.grant.Allows(key) {
		return ErrDenied
	}
	if len(data) > ValueMost || len(seed.state.Entries) >= EntriesMost {
		return ErrQuota
	}
	if _, exists := seed.state.Entries[key]; exists {
		return ErrConflict
	}
	seed.state.Entries[key] = Entry{Revision: rand.Text(), Data: base64.StdEncoding.EncodeToString(data)}
	return nil
}

func (seed *Seed) Blob(key string, data []byte) (string, error) {
	if !seed.grant.Allows(key) || !seed.grant.Blobs {
		return "", ErrDenied
	}
	if len(data) > DataMost || len(seed.state.Blobs) >= BlobsMost {
		return "", ErrQuota
	}
	blob := &Blob{Key: key, Complete: true, Bytes: len(data)}
	for len(data) > 0 {
		size := min(len(data), ChunkMost)
		blob.Chunks = append(blob.Chunks, base64.StdEncoding.EncodeToString(data[:size]))
		data = data[size:]
	}
	handle := rand.Text()
	seed.state.Blobs[handle] = blob
	return handle, nil
}

func (seed *Seed) Encode() (json.RawMessage, error) {
	if err := seed.state.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(seed.state)
}

func (state *State) ReadArchive(grant *extension.StoragePermission, key string, reference func([]byte) (string, int, error)) ([]byte, error) {
	if !grant.Allows(key) {
		return nil, ErrDenied
	}
	entry, found := state.Entries[key]
	if !found {
		return nil, nil
	}
	data, err := decodeData(entry.Data, ValueMost)
	if err != nil || reference == nil {
		return data, err
	}
	handle, size, err := reference(data)
	if err != nil || handle == "" {
		return data, err
	}
	blob := state.Blobs[handle]
	if !grant.Blobs || blob == nil || !blob.Complete || blob.Key != key || blob.Bytes != size {
		return nil, ErrCorrupt
	}
	data = make([]byte, 0, size)
	for _, chunk := range blob.Chunks {
		part, err := decodeData(chunk, ChunkMost)
		if err != nil {
			return nil, err
		}
		data = append(data, part...)
	}
	return data, nil
}
