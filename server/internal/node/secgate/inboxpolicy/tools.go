package inboxpolicy

import (
	"strings"
)

// IsContentSearchTool reports whether a tool searches file contents (grep-like), whose payload
// key semantics differ from path-list tools.
func IsContentSearchTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "grep", "grep_search", "ripgrep":
		return true
	}
	return false
}

// IsTextEditTool reports whether a tool edits text in place (target key handling).
func IsTextEditTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "edit", "multiedit", "edit_file", "replace_file_content", "multi_replace_file_content":
		return true
	}
	return false
}

// IsRecursiveSearchTool reports whether a tool enumerates or searches directories recursively,
// which must fail closed on a directory candidate even without an explicit path.
func IsRecursiveSearchTool(toolName string) bool {
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "grep", "glob", "grep_search", "find_by_name", "list_dir", "search_files", "find_files", "ripgrep", "fd":
		return true
	}
	return false
}

// IsFileOrSearchTool reports whether a tool touches a file or searches the filesystem at all.
func IsFileOrSearchTool(toolName string) bool {
	if IsRecursiveSearchTool(toolName) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(toolName)) {
	case "read", "write", "edit", "multiedit", "notebookedit",
		"view_file", "read_file", "write_to_file", "write_file",
		"replace_file_content", "multi_replace_file_content", "edit_file",
		"delete_file", "move_file", "remove_file", "rename_file", "copy_file",
		"notebook_edit", "view_file_outline", "view_code_item":
		return true
	}
	return false
}

// AppendStringOrSlice appends a JSON string or []any of strings to out. The boolean reports
// whether every element was a string (a non-string element makes the caller recurse/fail closed).
func AppendStringOrSlice(val any, out *[]string) bool {
	switch x := val.(type) {
	case string:
		if x != "" {
			*out = append(*out, x)
		}
		return true
	case []any:
		allStrings := true
		for _, item := range x {
			if s, ok := item.(string); ok {
				if s != "" {
					*out = append(*out, s)
				}
			} else {
				allStrings = false
			}
		}
		return allStrings
	}
	return false
}

// CollectToolPaths walks a decoded tool payload (map[string]any / []any) and extracts path,
// cwd and pattern strings under the known key names. It returns overflow=true when the nesting
// depth exceeds the bounded recursion, which the caller treats as fail-closed.
func CollectToolPaths(v any, depth int, paths, cwds, patterns *[]string, skipPatternKey, skipTargetKey bool) bool {
	if depth > 8 {
		return true
	}
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			switch strings.ReplaceAll(strings.ToLower(k), "_", "") {
			case "filepath", "filepaths", "notebookpath", "path", "paths", "absolutepath", "targetfile",
				"directorypath", "directories", "searchpath", "searchpaths", "searchdirectory",
				"source", "destination", "targets",
				"filename", "file", "files", "dir", "directory", "uri", "fileuri",
				"root", "rootdir", "rootpath":
				if !AppendStringOrSlice(val, paths) {
					if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
						return true
					}
				}
			case "target":
				if !skipTargetKey {
					if !AppendStringOrSlice(val, paths) {
						if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
							return true
						}
					}
				} else if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
					return true
				}
			case "cwd", "workdir", "workingdirectory":
				if !AppendStringOrSlice(val, cwds) {
					if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
						return true
					}
				}
			case "pattern":
				if !skipPatternKey {
					if !AppendStringOrSlice(val, patterns) {
						if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
							return true
						}
					}
				} else if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
					return true
				}
			case "glob", "include":
				if !AppendStringOrSlice(val, patterns) {
					if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
						return true
					}
				}
			default:
				if CollectToolPaths(val, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
					return true
				}
			}
		}
	case []any:
		for _, item := range x {
			if CollectToolPaths(item, depth+1, paths, cwds, patterns, skipPatternKey, skipTargetKey) {
				return true
			}
		}
	}
	return false
}
