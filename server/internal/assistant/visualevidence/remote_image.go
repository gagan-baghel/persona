package visualevidence

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/proto"
)

// DeviceCall is the manager-to-node RPC seam used by ReadTaskImage.
type DeviceCall func(ctx context.Context, machine, method string, params, out any) error

// ReadTaskImage streams one already-contained image from a task-bound node, enforcing the same
// 5 MiB cap and magic-byte validation as local reads. Transport failures carry stable codes.
func ReadTaskImage(ctx context.Context, machine, p string, maxBytes int64, call DeviceCall) (string, []byte, string, error) {
	var head proto.FileChunk
	if err := call(ctx, machine, "file.chunk", proto.FileChunkRequest{Path: p}, &head); err != nil {
		return "", nil, RemoteReadCode(ctx, err), err
	}
	if head.Size <= 0 {
		return "", nil, CodeInvalidFormat, errors.New("image file is empty")
	}
	if head.Size > maxBytes {
		return "", nil, CodeTooLarge, fmt.Errorf("image exceeds %d bytes", maxBytes)
	}
	data := make([]byte, 0, min(head.Size, int64(proto.FileDownloadChunkBytes)))
	for int64(len(data)) < head.Size {
		var chunk proto.FileChunk
		remaining := head.Size - int64(len(data))
		req := proto.FileChunkRequest{Path: p, Offset: int64(len(data)),
			Length: int(min(int64(proto.FileDownloadChunkBytes), remaining)), Revision: head.Revision}
		if err := call(ctx, machine, "file.chunk", req, &chunk); err != nil {
			return "", nil, RemoteReadCode(ctx, err), err
		}
		if len(chunk.Data) == 0 {
			return "", nil, CodeRemoteUnavailable, errors.New("image stream ended early")
		}
		if int64(len(chunk.Data)) > maxBytes-int64(len(data)) || int64(len(chunk.Data)) > remaining {
			return "", nil, CodeTooLarge, errors.New("image exceeded size limit while reading")
		}
		data = append(data, chunk.Data...)
	}
	if _, _, ok := botcard.DetectImageMIME(data); !ok {
		return "", nil, CodeInvalidFormat, errors.New("file bytes are not PNG, JPEG, WebP, or GIF")
	}
	name := filepath.Base(head.Name)
	if name == "" || name == "." {
		name = filepath.Base(p)
	}
	if name == "" || name == "." {
		name = "evidence.png"
	}
	return name, data, "", nil
}
