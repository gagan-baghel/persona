package persona.feature.settings

import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryPlacementRegion

data class SecondaryPlacementGroup(
    val title: Int,
    val sections: List<Pair<SecondaryPlacementRegion, Int>>,
)

val secondaryPlacementGroups = listOf(
    SecondaryPlacementGroup(R.string.settings_layout_conversation_list, listOf(
        SecondaryPlacementRegion.SidebarConversations to R.string.settings_layout_conversation_list,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_inbox, listOf(
        SecondaryPlacementRegion.InboxList to R.string.settings_layout_area_inbox_list,
        SecondaryPlacementRegion.InboxDetail to R.string.settings_layout_area_inbox_detail,
        SecondaryPlacementRegion.Messages to R.string.settings_layout_area_collaboration,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_tasks, listOf(
        SecondaryPlacementRegion.TasksBoard to R.string.settings_layout_area_tasks_board,
        SecondaryPlacementRegion.TaskDetail to R.string.settings_layout_area_task_detail,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_agents, listOf(
        SecondaryPlacementRegion.AgentsDirectory to R.string.settings_layout_area_agents_directory,
        SecondaryPlacementRegion.AgentRow to R.string.settings_layout_area_agent_row,
        SecondaryPlacementRegion.AgentWorktree to R.string.settings_layout_area_agent_worktree,
        SecondaryPlacementRegion.AgentHistory to R.string.settings_layout_area_agent_history,
        SecondaryPlacementRegion.AgentsBoard to R.string.settings_layout_area_agents_board,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_terminal, listOf(
        SecondaryPlacementRegion.Terminal to R.string.settings_layout_page_terminal,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_files, listOf(
        SecondaryPlacementRegion.FilePreview to R.string.settings_layout_area_file_preview,
        SecondaryPlacementRegion.FileBrowser to R.string.settings_layout_area_file_browser,
        SecondaryPlacementRegion.FileWorkspace to R.string.settings_layout_area_file_workspace,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_link_preview, listOf(
        SecondaryPlacementRegion.LinkPreview to R.string.settings_layout_page_link_preview,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_calendar, listOf(
        SecondaryPlacementRegion.TodoCalendar to R.string.settings_layout_page_calendar,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_published, listOf(
        SecondaryPlacementRegion.PublishedCard to R.string.settings_layout_page_published,
    )),
    SecondaryPlacementGroup(R.string.settings_layout_page_delivery, listOf(
        SecondaryPlacementRegion.Delivery to R.string.settings_layout_page_delivery,
    )),
)

val SecondaryAction.layoutLabel: Int get() = when (this) {
    SecondaryAction.ConversationDirectionMark -> R.string.settings_layout_direction_badge
    SecondaryAction.InboxFilters -> R.string.settings_layout_action_inbox_filters
    SecondaryAction.InboxSearch -> R.string.settings_layout_action_inbox_search
    SecondaryAction.InboxSources -> R.string.settings_layout_action_inbox_sources
    SecondaryAction.InboxSelection -> R.string.settings_layout_action_inbox_selection
    SecondaryAction.InboxCollaboration -> R.string.settings_layout_area_collaboration
    SecondaryAction.NewCollaboration -> R.string.settings_layout_action_new_collaboration
    SecondaryAction.CollaborationMentions -> R.string.settings_layout_action_collaboration_mentions
    SecondaryAction.InboxHandOff -> R.string.settings_layout_action_inbox_hand_off
    SecondaryAction.InboxStatus -> R.string.settings_layout_action_inbox_status
    SecondaryAction.InboxReplyQuote -> R.string.settings_layout_action_inbox_reply_quote
    SecondaryAction.TaskFind -> R.string.settings_layout_action_task_find
    SecondaryAction.TaskOpen -> R.string.settings_layout_action_task_open
    SecondaryAction.TaskDoneCheck -> R.string.settings_layout_action_task_done_check
    SecondaryAction.TaskQuiet -> R.string.settings_layout_action_task_quiet
    SecondaryAction.TaskDelete -> R.string.settings_layout_action_task_delete
    SecondaryAction.DirectorySearch -> R.string.settings_layout_action_directory_search
    SecondaryAction.DirectoryFilters -> R.string.settings_layout_action_directory_filters
    SecondaryAction.DirectoryGrouping -> R.string.settings_layout_action_directory_grouping
    SecondaryAction.DirectorySort -> R.string.settings_layout_action_directory_sort
    SecondaryAction.DirectoryStyle -> R.string.settings_layout_action_directory_style
    SecondaryAction.DirectoryNew -> R.string.settings_layout_action_directory_new
    SecondaryAction.DirectoryTerminalHistory -> R.string.settings_layout_action_directory_terminal_history
    SecondaryAction.DirectoryNewInGroup -> R.string.settings_layout_action_directory_new_in_group
    SecondaryAction.DirectoryGroupActions -> R.string.settings_layout_action_directory_group_actions
    SecondaryAction.AgentSeen -> R.string.settings_layout_action_agent_seen
    SecondaryAction.AgentAttach -> R.string.settings_layout_action_agent_attach
    SecondaryAction.AgentPin -> R.string.settings_layout_action_agent_pin
    SecondaryAction.AgentRename -> R.string.settings_layout_action_agent_rename
    SecondaryAction.AgentMute -> R.string.settings_layout_action_agent_mute
    SecondaryAction.AgentHandOff -> R.string.settings_layout_action_agent_hand_off
    SecondaryAction.AgentLinkTodo -> R.string.settings_layout_action_agent_link_todo
    SecondaryAction.AgentUnlinkTodo -> R.string.settings_layout_action_agent_unlink_todo
    SecondaryAction.AgentCopyFolder -> R.string.settings_layout_action_agent_copy_folder
    SecondaryAction.AgentCopyResume -> R.string.settings_layout_action_agent_copy_resume
    SecondaryAction.AgentArchive -> R.string.settings_layout_action_agent_archive
    SecondaryAction.AgentClose -> R.string.settings_layout_action_agent_close
    SecondaryAction.AgentDelete -> R.string.settings_layout_action_agent_delete
    SecondaryAction.WorktreeNewChild -> R.string.settings_layout_action_worktree_new_child
    SecondaryAction.WorktreeRename -> R.string.settings_layout_action_worktree_rename
    SecondaryAction.WorktreeCopyName -> R.string.settings_layout_action_worktree_copy_name
    SecondaryAction.WorktreeCopyPath -> R.string.settings_layout_action_worktree_copy_path
    SecondaryAction.WorktreeDelete -> R.string.settings_layout_action_worktree_delete
    SecondaryAction.HistoryFilter -> R.string.settings_layout_action_history_filter
    SecondaryAction.HistoryResume -> R.string.settings_layout_action_history_resume
    SecondaryAction.HistoryRefresh -> R.string.settings_layout_action_history_refresh
    SecondaryAction.HistoryRestore -> R.string.settings_layout_action_history_restore
    SecondaryAction.HistoryCompare -> R.string.settings_layout_action_history_compare
    SecondaryAction.BoardSelect -> R.string.settings_layout_action_board_select
    SecondaryAction.BoardMove -> R.string.settings_layout_action_board_move
    SecondaryAction.BoardPin -> R.string.settings_layout_action_board_pin
    SecondaryAction.BoardRename -> R.string.settings_layout_action_board_rename
    SecondaryAction.BoardReorder -> R.string.settings_layout_action_board_reorder
    SecondaryAction.TerminalNew -> R.string.settings_layout_action_terminal_new
    SecondaryAction.TerminalSettings -> R.string.settings_layout_action_terminal_settings
    SecondaryAction.TerminalWrap -> R.string.settings_layout_action_terminal_wrap
    SecondaryAction.TerminalFind -> R.string.settings_layout_action_terminal_find
    SecondaryAction.TerminalLineInput -> R.string.settings_layout_action_terminal_line_input
    SecondaryAction.TerminalShortcuts -> R.string.settings_layout_action_terminal_shortcuts
    SecondaryAction.FileViewMode -> R.string.settings_layout_action_file_view_mode
    SecondaryAction.FileReload -> R.string.settings_layout_action_file_reload
    SecondaryAction.FileHidden -> R.string.settings_layout_action_file_hidden
    SecondaryAction.FileDownload -> R.string.settings_layout_action_file_download
    SecondaryAction.FileRename -> R.string.settings_layout_action_file_rename
    SecondaryAction.FileMove -> R.string.settings_layout_action_file_move
    SecondaryAction.FileCopyPath -> R.string.settings_layout_action_file_copy_path
    SecondaryAction.FileDelete -> R.string.settings_layout_action_file_delete
    SecondaryAction.WorkspaceBrowser -> R.string.settings_layout_action_workspace_browser
    SecondaryAction.WorkspaceGit -> R.string.settings_layout_action_workspace_git
    SecondaryAction.GitRefresh -> R.string.settings_layout_action_git_refresh
    SecondaryAction.GitHistory -> R.string.settings_layout_action_git_history
    SecondaryAction.WorkspaceReview -> R.string.settings_layout_action_workspace_review
    SecondaryAction.GitBranches -> R.string.settings_layout_action_git_branches
    SecondaryAction.GitStashes -> R.string.settings_layout_action_git_stashes
    SecondaryAction.GitPush -> R.string.settings_layout_action_git_push
    SecondaryAction.GitStageAll -> R.string.settings_layout_action_git_stage_all
    SecondaryAction.LinkCopy -> R.string.settings_layout_action_link_copy
    SecondaryAction.LinkOpen -> R.string.settings_layout_action_link_open
    SecondaryAction.SelectMessages -> R.string.settings_layout_action_select_messages
    SecondaryAction.ExportImage -> R.string.settings_layout_action_export_image
    SecondaryAction.TaskWorkspace -> R.string.settings_layout_action_task_workspace
    SecondaryAction.DirectoryIncludeHidden -> R.string.settings_layout_action_include_hidden
    SecondaryAction.CalendarDeviceEvents -> R.string.settings_layout_action_device_events
    SecondaryAction.PageData -> R.string.settings_layout_action_page_data
    SecondaryAction.PageDelete -> R.string.settings_layout_action_page_delete
    SecondaryAction.StopBackgroundAndSend -> R.string.settings_layout_action_stop_background
    SecondaryAction.AgentShare -> R.string.settings_layout_action_chat_agent_share_title
    SecondaryAction.AgentFork -> R.string.settings_layout_action_chat_menu_fork
    SecondaryAction.FileTerminalHere -> R.string.settings_layout_action_files_open_terminal_here
    SecondaryAction.FileFolderZip -> R.string.settings_layout_action_files_download_folder_zip
    SecondaryAction.FileCompress -> R.string.settings_layout_action_files_compress
    SecondaryAction.FileBrowserShare -> R.string.settings_layout_action_files_share
    SecondaryAction.FilePreviewShare -> R.string.settings_layout_action_files_share
    SecondaryAction.LinkOpenApp -> R.string.settings_layout_action_chat_link_lark_app
    SecondaryAction.LinkShare -> R.string.settings_layout_action_chat_link_share
}
