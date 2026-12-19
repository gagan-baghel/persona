package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The remote knowledge folders' tools: a folder on one of the owner's computers (the knowledge base's settings'
// remote_folders), searched and read through its node (devicewire.KnowledgeSearch, KnowledgeRead). The root lists
// them with the assistant's tools and routes their calls here, in private sessions only (tools.go).
const (
	FolderSearchTool = "kb_folder_search"
	FolderReadTool   = "kb_folder_read"
)

// IsFolderTool says whether name is one of the remote knowledge folders' tools.
func IsFolderTool(name string) bool {
	return name == FolderSearchTool || name == FolderReadTool
}

func (c *Component) remoteKnowledgeFolders(ctx context.Context) []assistantwire.KBRemoteFolder {
	if set := c.Settings(ctx); set != nil && !set.Off {
		return set.RemoteFolders
	}
	return nil
}

// FolderTools are the folders' tools as prompts/mcp has them, while the knowledge base is on and names a folder.
func (c *Component) FolderTools(ctx context.Context) []proto.Tool {
	if len(c.remoteKnowledgeFolders(ctx)) == 0 {
		return nil
	}
	return prompts.WireTools([]string{FolderSearchTool, FolderReadTool}, false)
}

// FolderTool runs one of the folders' tools: kb_folder_search with no source or query lists the folders' names.
func (c *Component) FolderTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	var a struct {
		Source string `json:"source"`
		Query  string `json:"query"`
		Path   string `json:"path"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return "", err
	}
	folders := c.remoteKnowledgeFolders(ctx)
	if len(folders) == 0 {
		return "", errors.New("no remote knowledge folders are configured")
	}
	if name == FolderSearchTool && a.Source == "" && a.Query == "" {
		names := make([]string, 0, len(folders))
		for _, folder := range folders {
			names = append(names, folder.Name)
		}
		data, err := json.Marshal(names)
		return string(data), err
	}
	var folder *assistantwire.KBRemoteFolder
	for i := range folders {
		if a.Source != "" && folders[i].Name == a.Source {
			if folder != nil {
				return "", fmt.Errorf("knowledge folder name %q is configured more than once", a.Source)
			}
			folder = &folders[i]
		}
	}
	if folder == nil {
		return "", fmt.Errorf("unknown knowledge folder %q; call %s with no arguments to list sources", a.Source, FolderSearchTool)
	}
	if folder.Machine == "" || folder.Machine == assistantwire.DeviceAll || folder.Path == "" {
		return "", fmt.Errorf("knowledge folder %q needs a computer and folder path", a.Source)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var err error
	var result any
	action := "be read"
	switch name {
	case FolderSearchTool:
		action = "be searched"
		if strings.TrimSpace(a.Query) == "" {
			return "", errors.New("knowledge folder search needs a query")
		}
		if a.Limit <= 0 {
			a.Limit = 40
		}
		request := devicewire.KnowledgeSearchRequest{KnowledgeFolder: folder.KnowledgeFolder, Query: a.Query, Limit: a.Limit}
		var out devicewire.KnowledgeSearchResult
		err = c.host.Call(ctx, folder.Machine, devicewire.KnowledgeSearch, request, &out)
		result = out
	case FolderReadTool:
		request := devicewire.KnowledgeReadRequest{KnowledgeFolder: folder.KnowledgeFolder, Path: a.Path}
		var out devicewire.KnowledgeReadResult
		err = c.host.Call(ctx, folder.Machine, devicewire.KnowledgeRead, request, &out)
		result = out
	}
	if errors.Is(err, apierr.ErrOffline) || errors.Is(err, rpc.ErrClosed) || errors.Is(err, assistantwire.ErrNoDevice) ||
		errors.Is(err, devices.ErrNoMachine) || errors.Is(err, context.DeadlineExceeded) {
		return "", fmt.Errorf("knowledge folder %q is unreachable; check that its computer is connected", a.Source)
	}
	if err != nil {
		return "", fmt.Errorf("knowledge folder %q could not %s; check the folder, file permissions and node version", a.Source, action)
	}
	data, err := json.Marshal(result)
	return string(data), err
}
