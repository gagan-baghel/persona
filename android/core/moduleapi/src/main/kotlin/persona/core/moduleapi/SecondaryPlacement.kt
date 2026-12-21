package persona.core.moduleapi

import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.remember
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.contracts.UIPlacementAccess
import persona.core.contracts.UIPlacementEditorState
import persona.core.contracts.UIPlacementSnapshot
import persona.core.contracts.generated.UIPlacementID
import persona.core.contracts.generated.UIPlacementRegionID
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.contracts.generated.UIPlacementVisibility.Hidden
import persona.core.contracts.generated.UIPlacementVisibility.More
import persona.core.contracts.generated.UIPlacementVisibility.Pinned
import persona.core.designsystem.LocalWindowLayout

enum class SecondaryPlacementRegion(private val surface: String) {
    SidebarConversations("navigation.sidebar-conversations"),
    InboxList("inbox.list-toolbar"),
    InboxDetail("inbox.detail-toolbar"),
    Messages("messages.workspace-toolbar"),
    TasksBoard("tasks.board-toolbar"),
    TaskDetail("tasks.detail-toolbar"),
    AgentsDirectory("agents.directory-actions"),
    AgentRow("agents.row-menu"),
    AgentWorktree("agents.worktree-actions"),
    AgentHistory("agents.history-actions"),
    AgentsBoard("agents.workspace-board-toolbar"),
    Terminal("terminal.history-and-pane-actions"),
    FilePreview("files.preview-toolbar"),
    FileBrowser("files.browser-toolbar"),
    FileWorkspace("files.workspace-tabs"),
    LinkPreview("web-and-document-preview.toolbar"),
    MessageFooter("message.footer"),
    TodoCalendar("todos.calendar-options"),
    PublishedCard("published.card-actions"),
    Delivery("conversation.delivery-actions");

    val namespace = surface.substringBefore('.')
    val actions by lazy { SecondaryAction.entries.filter { it.surface == this } }
    val region by lazy {
        val defaults = actions.associate { it.id to it.nativeVisibility }
        UIPlacementRegion(UIPlacementRegionID("core/$surface"), defaults.keys, nativeVisibility = defaults)
    }
}

/** A native action and its visibility before the Hub accepts a layout. */
interface PlacementAction {
    val name: String
    val id: UIPlacementID
    val defaultVisibility: UIPlacementVisibility
}

/** Native fallback buckets apply until the current Hub accepts the Android entry. */
enum class SecondaryAction(
    val surface: SecondaryPlacementRegion,
    name: String,
    override val defaultVisibility: UIPlacementVisibility = Hidden,
) : PlacementAction {
    ConversationDirectionMark(SecondaryPlacementRegion.SidebarConversations, "conversation-row-direction-badge", Hidden),
    InboxFilters(SecondaryPlacementRegion.InboxList, "filters", Pinned),
    InboxSearch(SecondaryPlacementRegion.InboxList, "search", Pinned),
    InboxSources(SecondaryPlacementRegion.InboxList, "source-scopes", Pinned),
    InboxSelection(SecondaryPlacementRegion.InboxList, "selection-actions", Pinned),
    InboxCollaboration(SecondaryPlacementRegion.InboxList, "collaboration-groups", Hidden),
    InboxHandOff(SecondaryPlacementRegion.InboxDetail, "hand-off", Pinned),
    InboxStatus(SecondaryPlacementRegion.InboxDetail, "detail-status", Pinned),
    InboxReplyQuote(SecondaryPlacementRegion.InboxDetail, "reply-quote", Pinned),
    NewCollaboration(SecondaryPlacementRegion.Messages, "new-collaboration", Hidden),
    CollaborationMentions(SecondaryPlacementRegion.Messages, "collaboration-mentions", Hidden),
    TaskFind(SecondaryPlacementRegion.TasksBoard, "board-find", Pinned),
    TaskOpen(SecondaryPlacementRegion.TasksBoard, "open-detail", Pinned),
    TaskDoneCheck(SecondaryPlacementRegion.TaskDetail, "done-check", Pinned),
    TaskQuiet(SecondaryPlacementRegion.TaskDetail, "quiet", More),
    TaskDelete(SecondaryPlacementRegion.TaskDetail, "delete", More),
    DirectorySearch(SecondaryPlacementRegion.AgentsDirectory, "directory-search", More),
    DirectoryFilters(SecondaryPlacementRegion.AgentsDirectory, "directory-filters", Pinned),
    DirectoryGrouping(SecondaryPlacementRegion.AgentsDirectory, "directory-grouping", Pinned),
    DirectorySort(SecondaryPlacementRegion.AgentsDirectory, "directory-sort", More),
    DirectoryStyle(SecondaryPlacementRegion.AgentsDirectory, "directory-style", More),
    DirectoryNew(SecondaryPlacementRegion.AgentsDirectory, "directory-new-agent", Pinned),
    DirectoryTerminalHistory(SecondaryPlacementRegion.AgentsDirectory, "directory-terminal-history", More),
    DirectoryNewInGroup(SecondaryPlacementRegion.AgentsDirectory, "directory-new-in-group", Pinned),
    DirectoryGroupActions(SecondaryPlacementRegion.AgentsDirectory, "directory-group-actions", More),
    AgentPin(SecondaryPlacementRegion.AgentRow, "row-pin", More),
    AgentMute(SecondaryPlacementRegion.AgentRow, "row-mute", More),
    AgentLinkTodo(SecondaryPlacementRegion.AgentRow, "row-link-todo", More),
    AgentUnlinkTodo(SecondaryPlacementRegion.AgentRow, "row-unlink-todo", More),
    AgentAttach(SecondaryPlacementRegion.AgentRow, "row-attach", More),
    AgentRename(SecondaryPlacementRegion.AgentRow, "row-rename", More),
    AgentHandOff(SecondaryPlacementRegion.AgentRow, "row-hand-off", More),
    AgentSeen(SecondaryPlacementRegion.AgentRow, "row-seen", More),
    AgentCopyResume(SecondaryPlacementRegion.AgentRow, "row-copy-resume", More),
    AgentCopyFolder(SecondaryPlacementRegion.AgentRow, "row-copy-folder", More),
    AgentClose(SecondaryPlacementRegion.AgentRow, "row-close", More),
    AgentDelete(SecondaryPlacementRegion.AgentRow, "row-delete", More),
    AgentArchive(SecondaryPlacementRegion.AgentRow, "row-archive", More),
    WorktreeNewChild(SecondaryPlacementRegion.AgentWorktree, "worktree-new-child", More),
    WorktreeRename(SecondaryPlacementRegion.AgentWorktree, "worktree-rename", More),
    WorktreeCopyName(SecondaryPlacementRegion.AgentWorktree, "worktree-copy-name", More),
    WorktreeCopyPath(SecondaryPlacementRegion.AgentWorktree, "worktree-copy-path", More),
    WorktreeDelete(SecondaryPlacementRegion.AgentWorktree, "worktree-delete", More),
    HistoryFilter(SecondaryPlacementRegion.AgentHistory, "history-filter", Pinned),
    HistoryResume(SecondaryPlacementRegion.AgentHistory, "history-resume", Pinned),
    HistoryRefresh(SecondaryPlacementRegion.AgentHistory, "history-refresh", Pinned),
    HistoryRestore(SecondaryPlacementRegion.AgentHistory, "history-restore", Pinned),
    HistoryCompare(SecondaryPlacementRegion.AgentHistory, "history-compare-runs", More),
    BoardSelect(SecondaryPlacementRegion.AgentsBoard, "board-select", Pinned),
    BoardRename(SecondaryPlacementRegion.AgentsBoard, "board-rename", More),
    BoardPin(SecondaryPlacementRegion.AgentsBoard, "board-pin", More),
    BoardReorder(SecondaryPlacementRegion.AgentsBoard, "board-reorder", More),
    BoardMove(SecondaryPlacementRegion.AgentsBoard, "board-move", More),
    TerminalNew(SecondaryPlacementRegion.Terminal, "new", Pinned),
    TerminalSettings(SecondaryPlacementRegion.Terminal, "settings", Pinned),
    TerminalWrap(SecondaryPlacementRegion.Terminal, "wrap", More),
    TerminalFind(SecondaryPlacementRegion.Terminal, "find", Hidden),
    TerminalLineInput(SecondaryPlacementRegion.Terminal, "line-input", Hidden),
    TerminalShortcuts(SecondaryPlacementRegion.Terminal, "shortcuts", Hidden),
    FileViewMode(SecondaryPlacementRegion.FilePreview, "view-mode", More),
    FileReload(SecondaryPlacementRegion.FilePreview, "preview-reload", More),
    FileHidden(SecondaryPlacementRegion.FileBrowser, "hidden-files", More),
    FileCopyPath(SecondaryPlacementRegion.FileBrowser, "copy-path", More),
    FileDownload(SecondaryPlacementRegion.FileBrowser, "download", More),
    FileRename(SecondaryPlacementRegion.FileBrowser, "rename", More),
    FileMove(SecondaryPlacementRegion.FileBrowser, "move", More),
    FileDelete(SecondaryPlacementRegion.FileBrowser, "delete", More),
    WorkspaceBrowser(SecondaryPlacementRegion.FileWorkspace, "workspace-browser", Pinned),
    WorkspaceGit(SecondaryPlacementRegion.FileWorkspace, "workspace-git", Pinned),
    GitRefresh(SecondaryPlacementRegion.FileWorkspace, "git-refresh", Pinned),
    GitHistory(SecondaryPlacementRegion.FileWorkspace, "git-history", Pinned),
    WorkspaceReview(SecondaryPlacementRegion.FileWorkspace, "workspace-review", Hidden),
    GitBranches(SecondaryPlacementRegion.FileWorkspace, "git-branches", Hidden),
    GitStashes(SecondaryPlacementRegion.FileWorkspace, "git-stashes", Hidden),
    GitPush(SecondaryPlacementRegion.FileWorkspace, "git-push", Hidden),
    GitStageAll(SecondaryPlacementRegion.FileWorkspace, "git-stage-all", Hidden),
    LinkCopy(SecondaryPlacementRegion.LinkPreview, "copy-link", More),
    LinkOpen(SecondaryPlacementRegion.LinkPreview, "open-tab", More),
    SelectMessages(SecondaryPlacementRegion.MessageFooter, "select-messages", Hidden),
    ExportImage(SecondaryPlacementRegion.MessageFooter, "export-image", Hidden),
    TaskWorkspace(SecondaryPlacementRegion.TasksBoard, "open-workspace", Hidden),
    DirectoryIncludeHidden(SecondaryPlacementRegion.AgentsDirectory, "directory-include-hidden", Hidden),
    CalendarDeviceEvents(SecondaryPlacementRegion.TodoCalendar, "device-events", Hidden),
    PageData(SecondaryPlacementRegion.PublishedCard, "manage-data", Hidden),
    PageDelete(SecondaryPlacementRegion.PublishedCard, "permanent-delete", Hidden),
    StopBackgroundAndSend(SecondaryPlacementRegion.Delivery, "stop-background-and-send", Hidden),
    AgentShare(SecondaryPlacementRegion.AgentRow, "row-share", Hidden),
    AgentFork(SecondaryPlacementRegion.AgentRow, "row-fork", Hidden),
    FileTerminalHere(SecondaryPlacementRegion.FileBrowser, "open-terminal-here", Hidden),
    FileFolderZip(SecondaryPlacementRegion.FileBrowser, "download-folder-zip", Hidden),
    FileCompress(SecondaryPlacementRegion.FileBrowser, "compress", Hidden),
    FileBrowserShare(SecondaryPlacementRegion.FileBrowser, "browser-share", Hidden),
    FilePreviewShare(SecondaryPlacementRegion.FilePreview, "preview-share", Hidden),
    LinkOpenApp(SecondaryPlacementRegion.LinkPreview, "open-app", Hidden),
    LinkShare(SecondaryPlacementRegion.LinkPreview, "share", Hidden);

    override val id = UIPlacementID("core/${surface.namespace}.$name")

    // The Hub recommends new bindings hidden. These menus shipped before their bindings existed.
    // Preserve only those original native positions while the window has no accepted binding.
    internal val nativeVisibility: UIPlacementVisibility get() = when (this) {
        AgentShare, AgentFork, FileTerminalHere, FileFolderZip, FileCompress, FileBrowserShare,
        FilePreviewShare, LinkOpenApp, LinkShare -> More
        else -> defaultVisibility
    }
}

class SecondaryPlacement(snapshot: UIPlacementSnapshot?, form: UIPlacementFormFactor, private val surface: SecondaryPlacementRegion) {
    private val projection = snapshot?.project(surface.region, form)
    private val choices = projection?.entries.orEmpty().associate { it.id to it.visibility }

    fun choice(action: SecondaryAction): UIPlacementVisibility = choices[action.id] ?: action.nativeVisibility
    fun pinned(action: SecondaryAction) = choice(action) == Pinned
    fun more(action: SecondaryAction) = choice(action) == More
    fun shown(action: SecondaryAction) = choice(action) != Hidden

    fun order(actions: List<SecondaryAction>) = projection?.order(actions) { it.id } ?: actions

    /** A tool bound to another region would silently ignore this menu's user choices. */
    fun <T> bind(action: SecondaryAction, item: T): Pair<SecondaryAction, T> {
        require(action.surface == surface)
        return action to item
    }

    /** A native contextual menu has one surface for both visible buckets. A null key is owned by the host. */
    fun <T> menu(actions: List<Pair<SecondaryAction?, T>>): List<T> =
        (projection?.order(actions) { it.first?.id } ?: actions)
            .filter { (action, _) -> action == null || shown(action) }
            .map { it.second }
}

fun UIPlacementEditorState.secondaryPlacementSnapshot(): UIPlacementSnapshot? =
    snapshot.takeIf { access == UIPlacementAccess.Ready || access == UIPlacementAccess.Saving }

@Composable
fun secondaryPlacementForm() =
    if (LocalWindowLayout.current.regular) UIPlacementFormFactor.Regular else UIPlacementFormFactor.Compact

@Composable
fun rememberSecondaryPlacement(surface: SecondaryPlacementRegion): SecondaryPlacement {
    val source = LocalUIPlacementState.current
    val state = key(source) { source?.collectAsStateWithLifecycle()?.value }
    val snapshot = state?.secondaryPlacementSnapshot()
    val form = secondaryPlacementForm()
    return remember(snapshot, form, surface) { SecondaryPlacement(snapshot, form, surface) }
}
