package larkcli

import (
	"context"

	cli "github.com/nwverse/persona/server/extensions/lark/larkcli"
)

// DownloadImage binds the authorized resource to the only permitted download.
func (r *Runner) DownloadImage(ctx context.Context, message, key string, limit int64) ([]byte, error) {
	data, err := cli.DownloadImage(ctx, message, key, limit, func(path string) error {
		_, err := r.Run(ctx, "im", "+messages-resources-download", "--message-id", message, "--file-key", key, "--type", "image", "--output", path)
		return err
	})
	if err == context.Canceled || err == context.DeadlineExceeded {
		return nil, cliError(KindTimeout, err)
	}
	return data, err
}
