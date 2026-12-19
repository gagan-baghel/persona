package uiplacementshttp

import "github.com/nwverse/persona/server/internal/assistantwire"

func globalAgentBuckets() []assistantwire.UIPlacementBucket {
	return []assistantwire.UIPlacementBucket{
		{
			Scope: "global", RegionID: "core/agents.directory-actions",
			Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement("core/agents.directory-search", pinned, "web", "android", "harmony", "ios", "macos"),
				hostedPlacement("core/agents.directory-filters", pinned, "web", "android", "harmony", "ios", "macos"),
				hostedPlacement("core/agents.directory-grouping", pinned, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.directory-sort", pinned, "web", "android", "ios"),
				hostedPlacement("core/agents.directory-style", more, "web", "android", "ios"),
				hostedPlacement("core/agents.directory-new-agent", pinned, "web", "android", "harmony", "ios"),
				web("core/agents.directory-new-terminal", more),
				hostedPlacement("core/agents.directory-shell", more, "web", "ios"),
				hostedPlacement("core/agents.directory-terminal-history", pinned, "web", "android"),
				hostedPlacement("core/agents.directory-new-in-group", pinned, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.directory-group-actions", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.directory-include-hidden", hidden, "android"),
			},
		},
		{
			Scope: "global", RegionID: "core/agents.row-menu",
			Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement("core/agents.row-seen", more, "web", "android", "harmony", "ios"),
				web("core/agents.row-promote-unread", hidden),
				hostedPlacement("core/agents.row-attach", more, "web", "android", "ios"),
				web("core/agents.row-open-spatial", more),
				web("core/agents.row-open-split", more),
				hostedPlacement("core/agents.row-pin", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.row-rename", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.row-mute", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.row-hand-off", more, "web", "android", "ios"),
				hostedPlacement("core/agents.row-link-todo", more, "web", "android", "ios"),
				hostedPlacement("core/agents.row-unlink-todo", more, "web", "android", "ios"),
				hostedPlacement("core/agents.row-move-direction", more, "web", "ios"),
				hostedPlacement("core/agents.row-copy-folder", more, "web", "android", "ios"),
				hostedPlacement("core/agents.row-copy-resume", more, "web", "android", "ios"),
				hostedPlacement("core/agents.row-archive", more, "web", "android"),
				hostedPlacement("core/agents.row-close", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.row-delete", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.row-share", hidden, "android"),
				hostedPlacement("core/agents.row-fork", hidden, "android"),
			},
		},
		{
			Scope: "global", RegionID: "core/agents.worktree-actions",
			Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement("core/agents.worktree-open", more, "web", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-new-agent", more, "web", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-new-child", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-rename", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-copy-name", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-copy-path", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-parent", more, "web", "harmony", "ios"),
				web("core/agents.worktree-close", more),
				hostedPlacement("core/agents.worktree-delete", more, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.worktree-close-space", more, "web", "harmony"),
			},
		},
		{
			Scope: "global", RegionID: "core/agents.history-actions",
			Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement("core/agents.history-filter", pinned, "web", "android", "harmony"),
				hostedPlacement("core/agents.history-resume", pinned, "web", "android"),
				hostedPlacement("core/agents.history-refresh", pinned, "web", "android"),
				hostedPlacement("core/agents.history-restore", pinned, "web", "android", "harmony", "ios"),
				hostedPlacement("core/agents.history-compare-runs", more, "web", "android"),
			},
		},
		{
			Scope: "global", RegionID: "core/agents.workspace-board-toolbar",
			Entries: []assistantwire.UIPlacementEntry{
				hostedPlacement("core/agents.board-select", pinned, "web", "android"),
				hostedPlacement("core/agents.board-move", more, "web", "android"),
				hostedPlacement("core/agents.board-pin", more, "web", "android"),
				hostedPlacement("core/agents.board-rename", more, "web", "android"),
				hostedPlacement("core/agents.board-reorder", more, "web", "android"),
			},
		},
	}
}

func webCompactAgentDefaults() []assistantwire.UIPlacementBucket {
	return []assistantwire.UIPlacementBucket{
		{
			Scope: "web:compact", RegionID: "core/agents.directory-actions",
			Entries: []assistantwire.UIPlacementEntry{
				{ID: "core/agents.directory-new-agent", Visibility: more},
			},
		},
	}
}

func nativeAgentDefaults() []assistantwire.UIPlacementBucket {
	androidDirectoryDefaults := []assistantwire.UIPlacementEntry{
		{ID: "core/agents.directory-search", Visibility: more},
		{ID: "core/agents.directory-sort", Visibility: more},
		{ID: "core/agents.directory-terminal-history", Visibility: more},
	}
	iosDirectoryDefaults := []assistantwire.UIPlacementEntry{
		{ID: "core/agents.directory-search", Visibility: hidden},
		{ID: "core/agents.directory-grouping", Visibility: more},
		{ID: "core/agents.directory-sort", Visibility: more},
	}
	return []assistantwire.UIPlacementBucket{
		{Scope: "android:compact", RegionID: "core/agents.directory-actions", Entries: androidDirectoryDefaults},
		{Scope: "android:regular", RegionID: "core/agents.directory-actions", Entries: androidDirectoryDefaults},
		{
			Scope: "harmony:compact", RegionID: "core/agents.directory-actions",
			Entries: []assistantwire.UIPlacementEntry{
				{ID: "core/agents.directory-search", Visibility: more},
				hostedPlacement("core/agents.directory-style", more, "harmony"),
				{ID: "core/agents.directory-new-in-group", Visibility: more},
			},
		},
		{Scope: "ios:compact", RegionID: "core/agents.directory-actions", Entries: iosDirectoryDefaults},
		{Scope: "ios:regular", RegionID: "core/agents.directory-actions", Entries: iosDirectoryDefaults},
		{
			Scope: "harmony:regular", RegionID: "core/agents.directory-actions",
			Entries: []assistantwire.UIPlacementEntry{
				{ID: "core/agents.directory-grouping", Visibility: more},
				{ID: "core/agents.directory-new-in-group", Visibility: more},
			},
		},
	}
}
