import { secondaryAction, secondaryPlacementLayout } from '../core/SecondaryPlacements';
import type { SecondaryAction } from '../core/SecondaryPlacements';
import type { NativePlacementActions, UIPlacementFormFactor } from '../core/UIPlacementProjection';
import { SecondaryMore } from './SecondaryPlacementActions';
import { common } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { fileIo, picker } from '@kit.CoreFileKit';
import { LengthMetrics } from '@kit.ArkUI';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { previewDocument } from '../platform/NativePreview';
import { PersonaEmptyState } from './PersonaEmptyState';
import { RichFileContentView } from './RichFileContentView';
import type {
  ArchiveEntry,
  ArchiveFlatRow,
  ArchiveListing,
  ArchiveMappedError,
  ArchiveTreeCounts,
  ArchiveTreeNode
} from '../core/FileArchive';
import {
  ARCHIVE_ENTRY_DOWNLOAD_MAX,
  ARCHIVE_MAX_ENTRY_BYTES,
  allFolderPaths,
  archiveEntryBlockReason,
  archiveTreeCounts,
  buildArchiveEntryPath,
  buildArchiveListPath,
  buildArchiveTree,
  classifyArchiveEntryRenderKind,
  decodeArchivePreviewText,
  defaultExpandedPaths,
  demoArchiveEntryData,
  demoArchiveListing,
  detectArchiveFormat,
  effectiveArchiveEntryLimit,
  extractArchiveErrorDetails,
  flattenArchiveTree,
  formatArchiveBytes,
  formatArchiveMtime,
  inferArchiveEntryMime,
  isArchiveEntryPreviewable,
  mapArchiveError,
  parseArchiveListResponse,
  shouldShowArchiveFilter,
  supportsFileArchiveFeature
} from '../core/FileArchive';

interface TemplatePair {
  key: string;
  value: string;
}

interface ArchiveEntryPayload {
  data: ArrayBuffer;
  contentType: string;
}

function formatArchiveString(key: string, pairs: TemplatePair[]): string {
  let text = tr(key);
  for (let i = 0; i < pairs.length; i++) {
    const pair = pairs[i];
    text = text.split('{' + pair.key + '}').join(pair.value);
  }
  return text;
}

@ComponentV2
export struct ArchivePreviewView {
  @Require @Param model: ClientModel;
  @Param placementFormFactor: UIPlacementFormFactor = 'compact';
  @Local private archiveFilterRevealed: boolean = false;
  @Require @Param machineId: string;
  @Require @Param filePath: string;
  @Param fileName: string = '';
  @Param cwd: string = '';
  @Param active: boolean = true;
  @Param isCompact: boolean = false;
  @Param downloadingWhole: boolean = false;
  @Event onDownloadWhole: () => void = (): void => {};
  @Event onOpenLink: (address: string) => void = (_address: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = false;
  @Local private listing: ArchiveListing | undefined = undefined;
  @Local private treeRoots: ArchiveTreeNode[] = [];
  @Local private flatRows: ArchiveFlatRow[] = [];
  @Local private counts: ArchiveTreeCounts = { files: 0, folders: 0, encrypted: 0, symlinks: 0, totalNodes: 0 };
  @Local private expandedPaths: Set<string> = new Set<string>();
  @Local private filterQuery: string = '';
  @Local private listError: ArchiveMappedError | undefined = undefined;

  @Local private selectedEntry: ArchiveEntry | undefined = undefined;
  @Local private entryLoading: boolean = false;
  @Local private entryText: string = '';
  @Local private entryIsText: boolean = false;
  @Local private entryBytes: ArrayBuffer | undefined = undefined;
  @Local private entryMime: string = '';
  @Local private entryTooLargeForText: boolean = false;
  @Local private entryError: ArchiveMappedError | undefined = undefined;
  @Local private actionBusy: boolean = false;
  @Local private actionError: string = '';

  private visible: boolean = false;
  private filterFocused: boolean = false;
  private loadedSourceKey: string = '';
  private listTicket: number = 0;
  private entryTicket: number = 0;

  private currentSourceKey(): string {
    return this.machineId + '\n' + this.cwd + '\n' + this.filePath;
  }

  @Computed get archivePlacement(): NativePlacementActions {
    return secondaryPlacementLayout(this.model.publicPlacementRead, this.placementFormFactor, 'filePreview');
  }

  @Monitor('archivePlacement')
  archivePlacementChanged(): void {
    if (this.archivePlacement.visibility.get('core/files.archive-filter') === 'hidden' && this.filterQuery) this.applyFilter('');
  }

  private downloadTarget(entry: ArchiveEntry): string {
    return this.model.scope() + ':' + String(this.model.connectionGeneration()) + ':' +
      this.machineId + ':' + this.filePath + ':' + entry.path;
  }

  @Builder entryDownload(entry: ArchiveEntry, identity: string, primary: boolean, tap: boolean = false) {
    if (this.archivePlacement.visibility.get('core/files.archive-entry-download') === 'pinned') {
      if (primary) {
        Button(tr('archive_preview_download_entry')).attributeModifier(ButtonStyles.primary).enabled(!this.actionBusy)
          .onClick(() => { void this.downloadSingleEntry(entry); })
      } else {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('download')).fontSize(Tokens.symbolFont).fontColor([IconActions.color('download', false)])
        }.attributeModifier(ButtonStyles.icon).accessibilityText(tr('archive_preview_download_entry'))
          .bindTips(tr('archive_preview_download_entry')).enabled(!this.actionBusy)
          .onClick(() => { if (tap) Haptics.tap(); void this.downloadSingleEntry(entry); })
          .id(identity)
      }
    } else if (this.archivePlacement.visibility.get('core/files.archive-entry-download') === 'more') {
      SecondaryMore({
        items: [secondaryAction('core/files.archive-entry-download', tr('archive_preview_download_entry'),
          !this.actionBusy, this.downloadTarget(entry))],
        run: (item: SecondaryAction) => {
          if (this.active && this.downloadTarget(entry) === item.identity && !this.actionBusy &&
            this.archivePlacement.visibility.get(item.id) === 'more') {
            if (tap) Haptics.tap();
            void this.downloadSingleEntry(entry);
          }
        }
      })
    }
  }

  private setFilterFocus(focused: boolean): void {
    if (this.filterFocused === focused) return;
    this.filterFocused = focused;
    if (focused) this.env.enterTextInput();
    else this.env.leaveTextInput();
  }

  aboutToAppear(): void {
    this.visible = true;
    if (this.active) void this.loadArchive();
  }

  aboutToDisappear(): void {
    this.visible = false;
    this.setFilterFocus(false);
    this.listTicket++;
    this.entryTicket++;
  }

  @Monitor('filePath', 'machineId', 'cwd', 'active')
  sourceChanged(): void {
    if (!this.visible || !this.active) return;
    if (this.currentSourceKey() !== this.loadedSourceKey || (!this.listing && !this.listError && !this.loading)) {
      void this.loadArchive();
    }
  }

  @Monitor('model.connected')
  connectionChanged(): void {
    if (!this.visible || !this.active || !this.model.connected) return;
    if (!this.listing && !this.loading && (!this.listError || this.listError.retryable)) {
      void this.loadArchive();
      return;
    }
    if (this.selectedEntry && this.entryError && this.entryError.retryable && !this.entryLoading) {
      void this.openEntryPreview(this.selectedEntry);
    }
  }

  private displayFileName(): string {
    if (this.fileName) return this.fileName;
    if (this.listing && this.listing.name) return this.listing.name;
    const parts = this.filePath.split(/[\\/]/);
    return parts[parts.length - 1] || this.filePath || 'archive';
  }

  private isListValid(ticket: number, generation: number, scope: string, targetPath: string, targetMachine: string): boolean {
    return this.visible &&
      this.active &&
      ticket === this.listTicket &&
      this.filePath === targetPath &&
      this.machineId === targetMachine &&
      this.model.owns(generation, scope);
  }

  private isEntryValid(ticket: number, generation: number, scope: string, targetPath: string, entryPath: string): boolean {
    return this.visible &&
      this.active &&
      ticket === this.entryTicket &&
      this.filePath === targetPath &&
      this.selectedEntry?.path === entryPath &&
      this.model.owns(generation, scope);
  }

  private rebuildRows(): void {
    this.flatRows = flattenArchiveTree(this.treeRoots, this.expandedPaths, this.filterQuery);
  }

  private resetEntryState(): void {
    this.entryTicket++;
    this.selectedEntry = undefined;
    this.entryLoading = false;
    this.entryText = '';
    this.entryIsText = false;
    this.entryBytes = undefined;
    this.entryMime = '';
    this.entryTooLargeForText = false;
    this.entryError = undefined;
    this.actionError = '';
  }

  private async loadArchive(): Promise<void> {
    const targetPath = this.filePath;
    const targetMachine = this.machineId;
    if (!targetPath) return;

    this.loadedSourceKey = this.currentSourceKey();
    const ticket = ++this.listTicket;
    const generation = this.model.connectionGeneration();
    const scope = this.model.scope();

    this.resetEntryState();
    this.listing = undefined;
    this.treeRoots = [];
    this.flatRows = [];
    this.counts = { files: 0, folders: 0, encrypted: 0, symlinks: 0, totalNodes: 0 };
    this.expandedPaths = new Set<string>();
    this.filterQuery = '';
    this.listError = undefined;
    this.actionError = '';

    if (!supportsFileArchiveFeature(this.model.features, this.model.demo)) {
      this.loading = false;
      this.listError = mapArchiveError(409, 'node_outdated', 'list');
      return;
    }

    this.loading = true;
    try {
      let nextListing: ArchiveListing;
      if (this.model.demo) {
        nextListing = demoArchiveListing(targetPath, this.fileName);
      } else {
        if (!targetMachine) {
          this.listError = mapArchiveError(0, '', 'list');
          return;
        }
        const url = buildArchiveListPath(targetMachine, targetPath, this.cwd);
        const raw = await this.model.repo().call(url);
        if (!this.isListValid(ticket, generation, scope, targetPath, targetMachine)) return;
        nextListing = parseArchiveListResponse(raw);
      }
      const roots = buildArchiveTree(nextListing.entries);
      this.listing = nextListing;
      this.treeRoots = roots;
      this.counts = archiveTreeCounts(roots);
      this.expandedPaths = defaultExpandedPaths(roots);
      this.rebuildRows();
    } catch (error) {
      if (!this.isListValid(ticket, generation, scope, targetPath, targetMachine)) return;
      const details = extractArchiveErrorDetails(error as Object);
      this.listError = mapArchiveError(details.status, details.code, 'list');
    } finally {
      if (ticket === this.listTicket) {
        this.loading = false;
      }
    }
  }

  private async fetchEntryBytes(entry: ArchiveEntry, inline: boolean): Promise<ArchiveEntryPayload> {
    if (this.model.demo) {
      const demoData = demoArchiveEntryData(entry.path);
      return { data: demoData.data, contentType: demoData.contentType };
    }
    const revision = this.listing ? this.listing.revision : '';
    const url = buildArchiveEntryPath(this.machineId, this.filePath, entry.path, this.cwd, revision, inline);
    const result = await this.model.repo().transport.requestBytes(url, 'GET');
    if (result.data.byteLength > ARCHIVE_ENTRY_DOWNLOAD_MAX) {
      throw new Error('archive_too_large');
    }
    return { data: result.data, contentType: result.contentType };
  }

  private async openEntryPreview(entry: ArchiveEntry): Promise<void> {
    const maxBytes = this.listing ? this.listing.maxEntryBytes : ARCHIVE_MAX_ENTRY_BYTES;
    if (!isArchiveEntryPreviewable(entry, maxBytes)) return;

    const targetPath = this.filePath;
    const ticket = ++this.entryTicket;
    const generation = this.model.connectionGeneration();
    const scope = this.model.scope();

    this.setFilterFocus(false);
    this.selectedEntry = entry;
    this.entryLoading = true;
    this.entryText = '';
    this.entryIsText = false;
    this.entryBytes = undefined;
    this.entryMime = inferArchiveEntryMime(entry.name || entry.path, entry.mime);
    this.entryTooLargeForText = false;
    this.entryError = undefined;
    this.actionError = '';

    try {
      const result = await this.fetchEntryBytes(entry, true);
      if (!this.isEntryValid(ticket, generation, scope, targetPath, entry.path)) return;

      const effectiveMime = inferArchiveEntryMime(entry.name || entry.path, result.contentType);
      this.entryMime = effectiveMime;
      this.entryBytes = result.data;

      const kind = classifyArchiveEntryRenderKind(entry.name || entry.path, effectiveMime);
      if (kind === 'image' || kind === 'audio' || kind === 'pdf' || kind === 'rich_binary') {
        this.entryIsText = false;
        return;
      }

      const decoded = decodeArchivePreviewText(result.data);
      if (decoded.ok) {
        this.entryIsText = true;
        this.entryText = decoded.text;
      } else if (decoded.tooLarge) {
        this.entryTooLargeForText = true;
        this.entryIsText = false;
      } else {
        this.entryIsText = false;
      }
    } catch (error) {
      if (!this.isEntryValid(ticket, generation, scope, targetPath, entry.path)) return;
      const details = extractArchiveErrorDetails(error as Object);
      this.entryError = mapArchiveError(details.status, details.code, 'entry');
      if (this.entryError.fallbackToDownload) {
        this.listError = this.entryError;
        this.resetEntryState();
      }
    } finally {
      if (ticket === this.entryTicket) {
        this.entryLoading = false;
      }
    }
  }

  private async downloadSingleEntry(entry: ArchiveEntry): Promise<void> {
    if (this.actionBusy || entry.dir) return;
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    if (!context) return;

    const generation = this.model.connectionGeneration();
    const scope = this.model.scope();
    const targetPath = this.filePath;
    this.actionBusy = true;
    this.actionError = '';
    try {
      let data = (this.selectedEntry?.path === entry.path && this.entryBytes) ? this.entryBytes : undefined;
      if (!data) {
        const fetched = await this.fetchEntryBytes(entry, false);
        if (!this.visible || !this.active || this.filePath !== targetPath || !this.model.owns(generation, scope)) return;
        data = fetched.data;
      }
      const options = new picker.DocumentSaveOptions();
      options.newFileNames = [entry.name || 'entry'];
      const viewPicker = new picker.DocumentViewPicker(context);
      const uris = await viewPicker.save(options);
      if (!uris || uris.length === 0) return;
      if (!this.visible || !this.active || this.filePath !== targetPath || !this.model.owns(generation, scope)) return;
      const output = fileIo.openSync(uris[0], fileIo.OpenMode.READ_WRITE);
      try {
        const written = fileIo.writeSync(output.fd, data);
        if (written !== data.byteLength) throw new Error('file_write_failed');
      } finally {
        fileIo.closeSync(output.fd);
      }
      Haptics.success();
      toastCenter.success(tr('archive_preview_entry_saved'));
    } catch (error) {
      if (!this.visible || !this.active || this.filePath !== targetPath || !this.model.owns(generation, scope)) return;
      const details = extractArchiveErrorDetails(error as Object);
      const mapped = mapArchiveError(details.status, details.code, 'entry');
      if (mapped.fallbackToDownload) {
        this.listError = mapped;
        this.resetEntryState();
      } else {
        this.actionError = tr(mapped.detailKey);
      }
    } finally {
      this.actionBusy = false;
    }
  }

  private async openSelectedEntryExternal(): Promise<void> {
    const entry = this.selectedEntry;
    const bytes = this.entryBytes;
    const context = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    if (!entry || !bytes || !context || this.actionBusy) return;
    if (!canIUse('SystemCapability.FileManagement.FilePreview.Core')) {
      this.actionError = tr('preview_unavailable');
      return;
    }
    const ticket = this.entryTicket;
    const generation = this.model.connectionGeneration();
    const scope = this.model.scope();
    const targetPath = this.filePath;
    this.actionBusy = true;
    this.actionError = '';
    try {
      await previewDocument(
        context,
        this.model.profile.hubId || this.model.profile.id,
        bytes,
        entry.name,
        this.entryMime || inferArchiveEntryMime(entry.name),
        (): boolean => this.isEntryValid(ticket, generation, scope, targetPath, entry.path)
      );
    } catch (_) {
      if (this.visible && ticket === this.entryTicket) {
        this.actionError = tr('preview_unavailable');
      }
    } finally {
      this.actionBusy = false;
    }
  }

  private async copySelectedEntryText(): Promise<void> {
    if (!this.entryIsText || !this.entryText) return;
    try {
      await pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, this.entryText)
      );
      Haptics.success();
      toastCenter.success(tr('done'));
    } catch (_) {
      Haptics.error();
    }
  }

  private toggleFolder(folderPath: string): void {
    Haptics.selection();
    const next = new Set<string>(this.expandedPaths);
    if (next.has(folderPath)) next.delete(folderPath);
    else next.add(folderPath);
    this.expandedPaths = next;
    this.rebuildRows();
  }

  private isAllExpanded(): boolean {
    if (this.counts.folders === 0) return false;
    return this.expandedPaths.size >= this.counts.folders;
  }

  private toggleExpandCollapseAll(): void {
    Haptics.selection();
    if (this.isAllExpanded()) {
      this.expandedPaths = new Set<string>();
    } else {
      this.expandedPaths = allFolderPaths(this.treeRoots);
    }
    this.rebuildRows();
  }

  private applyFilter(value: string): void {
    this.filterQuery = value;
    this.rebuildRows();
  }

  private folderAccessibilityLabel(row: ArchiveFlatRow): string {
    const stateLabel = tr(row.expanded ? 'archive_preview_state_expanded' : 'archive_preview_state_collapsed');
    return formatArchiveString('archive_preview_a11y_folder_toggle', [
      { key: 'name', value: row.node.name },
      { key: 'count', value: String(row.node.childCount) },
      { key: 'state', value: stateLabel }
    ]);
  }

  private entrySizeText(entry: ArchiveEntry): string {
    return entry.sizeKnown ? formatArchiveBytes(entry.size) : tr('archive_preview_size_unknown');
  }

  private fileAccessibilityLabel(entry: ArchiveEntry): string {
    let label = formatArchiveString('archive_preview_a11y_file_item', [
      { key: 'name', value: entry.name },
      { key: 'size', value: this.entrySizeText(entry) }
    ]);
    if (entry.encrypted) {
      label += ', ' + tr('archive_preview_encrypted_badge') + ', ' + tr('archive_preview_hint_encrypted');
    } else if (entry.symlink) {
      label += ', ' + tr('archive_preview_symlink_badge');
      if (entry.linkTarget) {
        label += ', ' + formatArchiveString('archive_preview_symlink_target', [{ key: 'target', value: entry.linkTarget }]);
      }
      label += ', ' + tr('archive_preview_hint_symlink');
    } else if (archiveEntryBlockReason(entry, this.maxEntryLimitBytes()) === 'too_large') {
      label += ', ' + tr('archive_preview_too_large_badge') + ', ' + formatArchiveString('archive_preview_hint_too_large', [
        { key: 'limit', value: formatArchiveBytes(effectiveArchiveEntryLimit(this.maxEntryLimitBytes())) }
      ]);
    }
    return label;
  }

  private summarySubtitle(): string {
    const base = formatArchiveString('archive_preview_summary', [
      { key: 'files', value: String(this.counts.files) },
      { key: 'folders', value: String(this.counts.folders) }
    ]);
    if (this.listing && this.listing.totalEntries > this.listing.entries.length) {
      const more = formatArchiveString('archive_preview_summary_more', [
        { key: 'shown', value: String(this.listing.entries.length) },
        { key: 'total', value: String(this.listing.totalEntries) }
      ]);
      return base + ' ' + more;
    }
    return base;
  }

  private maxEntryLimitBytes(): number {
    return this.listing ? this.listing.maxEntryBytes : ARCHIVE_MAX_ENTRY_BYTES;
  }

  @Builder
  private fallbackCard(mapped: ArchiveMappedError) {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceS }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph($r('sys.symbol.archivebox'))
            .fontSize('22vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
        }
        .width(Tokens.touch)
        .height(Tokens.touch)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(Colors.control)

        Text(this.displayFileName())
          .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .textAlign(TextAlign.Center)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })

        Text(tr(mapped.titleKey))
          .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .textAlign(TextAlign.Center)

        Text(tr(mapped.detailKey))
          .fontSize(Tokens.typeSize('secondary', this.isCompact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact))
          .fontColor(Colors.secondary)
          .textAlign(TextAlign.Center)

        Flex({
          wrap: FlexWrap.Wrap,
          justifyContent: FlexAlign.Center,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) }
        }) {
          if (mapped.retryable) {
            Button(tr('retry'))
              .attributeModifier(ButtonStyles.secondary)
              .onClick(() => {
                Haptics.tap();
                void this.loadArchive();
              })
              .id('archive.preview.retry')
          }
          Button(tr('archive_preview_download_archive'))
            .attributeModifier(ButtonStyles.primary)
            .enabled(!this.downloadingWhole)
            .onClick(() => {
              Haptics.tap();
              this.onDownloadWhole();
            })
            .id('archive.preview.download_whole')
        }
        .width('100%')
        .padding({ top: Tokens.spaceXs })
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .alignItems(HorizontalAlign.Center)
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: Tokens.radiusCard
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
    }
    .width('100%')
    .layoutWeight(1)
    .justifyContent(FlexAlign.Center)
    .id('archive.preview.fallback_card')
  }

  @Builder
  private badgePill(label: string, fg: ResourceColor, bg: ResourceColor) {
    Text(label)
      .fontSize(Tokens.typeSize('badge', this.isCompact))
      .minFontScale(Tokens.typeMinScale('badge'))
      .maxFontScale(Tokens.typeMaxScale('badge'))
      .lineHeight(Tokens.typeLineHeightVp('badge', this.env.fontScale, this.isCompact))
      .fontWeight(FontWeight.Medium)
      .fontColor(fg)
      .backgroundColor(bg)
      .borderRadius(Tokens.radiusControl)
      .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 2, bottom: 2 })
      .maxLines(1)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
  }

  @Builder
  private entryDetailView(entry: ArchiveEntry) {
    Column({ space: Tokens.gap }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('back'))
            .fontSize(Tokens.symbolFont)
            .fontColor([IconActions.color('back', false)])
        }
        .attributeModifier(ButtonStyles.icon)
        .accessibilityText(tr('archive_preview_back_to_list'))
        .bindTips(tr('archive_preview_back_to_list'))
        .onClick(() => {
          Haptics.tap();
          this.resetEntryState();
        })
        .id('archive.preview.entry.back')

        if (this.entryIsText && this.entryText.length > 0) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(IconActions.symbol('copy'))
              .fontSize(Tokens.symbolFont)
              .fontColor([IconActions.color('copy', false)])
          }
          .attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr('copy'))
          .bindTips(tr('copy'))
          .onClick(() => { void this.copySelectedEntryText(); })
          .id('archive.preview.entry.copy')
        }

        if (!this.entryIsText && this.entryBytes && canIUse('SystemCapability.FileManagement.FilePreview.Core')) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(IconActions.symbol('session_tools_preview_file'))
              .fontSize(Tokens.symbolFont)
              .fontColor([IconActions.color('session_tools_preview_file', false)])
          }
          .attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr('archive_preview_open_external'))
          .bindTips(tr('archive_preview_open_external'))
          .enabled(!this.actionBusy)
          .onClick(() => { void this.openSelectedEntryExternal(); })
          .id('archive.preview.entry.external')
        }

        this.entryDownload(entry, 'archive.preview.entry.download', false)
      }
      .width('100%')

      Column({ space: Tokens.spaceXxs }) {
        Text(entry.name)
          .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.isCompact))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
        Text(entry.path + ' · ' + this.entrySizeText(entry) +
          (formatArchiveMtime(entry.mtime) ? ' · ' + formatArchiveMtime(entry.mtime) : ''))
          .fontSize(Tokens.typeSize('caption', this.isCompact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)

      if (this.actionError) {
        Text(this.actionError)
          .fontSize(Tokens.typeSize('secondary', this.isCompact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact))
          .fontColor(Colors.danger)
          .width('100%')
      }

      if (this.entryLoading) {
        Column({ space: Tokens.spaceS }) {
          LoadingProgress().width(Tokens.touch).height(Tokens.touch)
          Text(tr('archive_preview_entry_loading'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else if (this.entryError) {
        this.fallbackCard(this.entryError)
      } else if (this.entryTooLargeForText) {
        Column({ space: Tokens.spaceM }) {
          Text(tr('archive_preview_entry_too_large_text'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)
          this.entryDownload(entry, '', true)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .padding(Tokens.spaceL)
      } else if (this.entryIsText || classifyArchiveEntryRenderKind(entry.name, this.entryMime) === 'image' ||
        classifyArchiveEntryRenderKind(entry.name, this.entryMime) === 'audio') {
        RichFileContentView({
          fileName: entry.name,
          filePath: entry.path, modePlacement: this.archivePlacement.visibility.get('core/files.view-mode') ?? 'pinned',
          mime: this.entryMime,
          text: this.entryText,
          isText: this.entryIsText,
          bytes: this.entryBytes,
          loadingBytes: false,
          renderMarkdownForMd: true,
          onOpenLink: (address: string): void => this.onOpenLink(address)
        })
      } else {
        Column({ space: Tokens.spaceM }) {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph(Symbols.document)
              .fontSize('24vp')
              .fontColor([Colors.secondary])
              .accessibilityLevel('no')
          }
          .width(Tokens.touch)
          .height(Tokens.touch)
          .borderRadius(Tokens.radiusControl)
          .backgroundColor(Colors.control)

          Text(tr('archive_preview_entry_binary_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)

          Text(formatArchiveString('archive_preview_entry_binary_detail', [
            { key: 'size', value: this.entrySizeText(entry) }
          ]))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.isCompact))
            .fontColor(Colors.secondary)
            .textAlign(TextAlign.Center)

          Flex({
            wrap: FlexWrap.Wrap,
            justifyContent: FlexAlign.Center,
            alignItems: ItemAlign.Center,
            alignContent: FlexAlign.Center,
            space: { main: LengthMetrics.vp(Tokens.gap), cross: LengthMetrics.vp(Tokens.gap) }
          }) {
            if (this.entryBytes && canIUse('SystemCapability.FileManagement.FilePreview.Core')) {
              Button(tr('archive_preview_open_external'))
                .attributeModifier(ButtonStyles.secondary)
                .enabled(!this.actionBusy)
                .onClick(() => { void this.openSelectedEntryExternal(); })
            }
            this.entryDownload(entry, '', true)
          }
          .width('100%')
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.surface)
        .borderRadius(Tokens.radiusCard)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: Tokens.radiusCard
        })
      }
    }
    .width('100%')
    .layoutWeight(1)
    .id('archive.preview.entry.detail')
  }

  @Builder
  private treeRow(row: ArchiveFlatRow) {
    Column({ space: Tokens.spaceXxs }) {
      Row({ space: Tokens.spaceS }) {
        if (row.node.dir) {
          SymbolGlyph(row.expanded ? Symbols.down : Symbols.expand)
            .fontSize('14vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
          SymbolGlyph(Symbols.folder)
            .fontSize('18vp')
            .fontColor([Colors.link])
            .accessibilityLevel('no')
          Text(row.node.name)
            .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .layoutWeight(1)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(String(row.node.childCount))
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 2, bottom: 2 })
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusControl)
        } else {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph(
              row.node.entry.encrypted
                ? $r('sys.symbol.lock')
                : (row.node.entry.symlink ? $r('sys.symbol.link') : Symbols.document)
            )
              .fontSize('18vp')
              .fontColor([
                row.node.entry.encrypted
                  ? Colors.workingMark
                  : (row.node.entry.symlink ? Colors.needsMark : Colors.secondary)
              ])
              .accessibilityLevel('no')

            Column({ space: 2 }) {
              Flex({
                wrap: FlexWrap.Wrap,
                alignItems: ItemAlign.Center,
                alignContent: FlexAlign.Center,
                space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
              }) {
                Text(row.node.name)
                  .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.env.fontScale, this.isCompact))
                  .fontColor(isArchiveEntryPreviewable(row.node.entry, this.maxEntryLimitBytes()) ? Colors.ink : Colors.secondary)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })

                if (row.node.entry.encrypted) {
                  this.badgePill(tr('archive_preview_encrypted_badge'), Colors.workingMark, Colors.workingWash)
                }
                if (row.node.entry.symlink) {
                  this.badgePill(tr('archive_preview_symlink_badge'), Colors.needsMark, Colors.needsWash)
                }
                if (!row.node.entry.encrypted && !row.node.entry.symlink &&
                  archiveEntryBlockReason(row.node.entry, this.maxEntryLimitBytes()) === 'too_large') {
                  this.badgePill(tr('archive_preview_too_large_badge'), Colors.danger, Colors.dangerWash)
                }
              }
              .width('100%')

              if (row.node.entry.symlink && row.node.entry.linkTarget) {
                Text(formatArchiveString('archive_preview_symlink_target', [{ key: 'target', value: row.node.entry.linkTarget }]))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
                  .fontColor(Colors.secondary)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
              }

              Text(
                (row.isFiltering && row.node.path !== row.node.name ? row.node.path + ' · ' : '') +
                this.entrySizeText(row.node.entry) +
                (formatArchiveMtime(row.node.entry.mtime) ? ' · ' + formatArchiveMtime(row.node.entry.mtime) : '')
              )
                .fontSize(Tokens.typeSize('caption', this.isCompact))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })

              if (row.node.entry.encrypted) {
                Text(tr('archive_preview_hint_encrypted'))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
                  .fontColor(Colors.workingMark)
              } else if (row.node.entry.symlink) {
                Text(tr('archive_preview_hint_symlink'))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
                  .fontColor(Colors.needsMark)
              } else if (archiveEntryBlockReason(row.node.entry, this.maxEntryLimitBytes()) === 'too_large') {
                Text(formatArchiveString('archive_preview_hint_too_large', [
                  { key: 'limit', value: formatArchiveBytes(effectiveArchiveEntryLimit(this.maxEntryLimitBytes())) }
                ]))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
                  .fontColor(Colors.danger)
              }
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
          }
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.touch })
          .accessibilityText(this.fileAccessibilityLabel(row.node.entry))
          .onClick(() => {
            if (isArchiveEntryPreviewable(row.node.entry, this.maxEntryLimitBytes())) {
              Haptics.tap();
              void this.openEntryPreview(row.node.entry);
            }
          })

          if (isArchiveEntryPreviewable(row.node.entry, this.maxEntryLimitBytes())) {
            this.entryDownload(row.node.entry, 'archive.preview.download_entry.' + row.node.path, false, true)
          }
        }
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.touch })
      .padding({
        left: Tokens.spaceM + Math.min(row.depth, 6) * 14,
        right: Tokens.spaceS,
        top: Tokens.spaceXs,
        bottom: Tokens.spaceXs
      })
      .accessibilityText(row.node.dir ? this.folderAccessibilityLabel(row) : '')
      .onClick(() => {
        if (row.node.dir) {
          this.toggleFolder(row.node.path);
        }
      })
    }
    .width('100%')
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusControl)
  }

  @Builder
  private treeHeader(listing: ArchiveListing) {
    Column({ space: Tokens.spaceS }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph($r('sys.symbol.archivebox'))
            .fontSize('18vp')
            .fontColor([Colors.link])
            .accessibilityLevel('no')
          Text(this.displayFileName())
            .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }

        if (listing.format || detectArchiveFormat(this.displayFileName())) {
          this.badgePill(
            formatArchiveString('archive_preview_format_badge', [
              { key: 'format', value: (listing.format || detectArchiveFormat(this.displayFileName())).toUpperCase() }
            ]),
            Colors.link,
            Colors.control
          )
        }
      }
      .width('100%')

      Text(this.summarySubtitle() + (listing.size > 0 ? ' · ' + formatArchiveBytes(listing.size) : ''))
        .fontSize(Tokens.typeSize('caption', this.isCompact))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.isCompact))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.secondary)
        .width('100%')

      if (listing.unsafeEntries > 0) {
        Text(formatArchiveString('archive_preview_unsafe_skipped', [
          { key: 'count', value: String(listing.unsafeEntries) }
        ]))
          .fontSize(Tokens.typeSize('caption', this.isCompact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.needsMark)
          .width('100%')
      }

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        if (this.counts.folders > 0) {
          Button(tr(this.isAllExpanded() ? 'archive_preview_collapse_all' : 'archive_preview_expand_all'))
            .attributeModifier(ButtonStyles.secondary)
            .onClick(() => { this.toggleExpandCollapseAll(); })
            .id('archive.preview.toggle_all')
        }

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('retry'))
            .fontSize(Tokens.symbolFont)
            .fontColor([IconActions.color('retry', false)])
        }
        .attributeModifier(ButtonStyles.icon)
        .accessibilityText(tr('retry'))
        .bindTips(tr('retry'))
        .onClick(() => {
          Haptics.tap();
          void this.loadArchive();
        })
        .id('archive.preview.refresh')

        Button(tr('archive_preview_download_archive'))
          .attributeModifier(ButtonStyles.primary)
          .enabled(!this.downloadingWhole)
          .onClick(() => {
            Haptics.tap();
            this.onDownloadWhole();
          })
          .id('archive.preview.header_download')
      }
      .width('100%')

      if (shouldShowArchiveFilter(listing, this.treeRoots, this.filterQuery) &&
        this.archivePlacement.visibility.get('core/files.archive-filter') === 'more') {
        SecondaryMore({
          items: [secondaryAction('core/files.archive-filter', tr('archive_preview_filter_placeholder'), true,
            this.filePath, this.archiveFilterRevealed || !!this.filterQuery)],
          run: (item: SecondaryAction) => {
            if (this.filePath !== item.identity || this.archivePlacement.visibility.get(item.id) !== 'more') return;
            this.archiveFilterRevealed = !(this.archiveFilterRevealed || !!this.filterQuery);
            if (!this.archiveFilterRevealed) this.applyFilter('');
          }
        })
      }
      if (shouldShowArchiveFilter(listing, this.treeRoots, this.filterQuery) &&
        (this.archivePlacement.visibility.get('core/files.archive-filter') === 'pinned' ||
          this.archivePlacement.visibility.get('core/files.archive-filter') === 'more' && (this.archiveFilterRevealed || !!this.filterQuery))) {
        Search({ value: this.filterQuery, placeholder: tr('archive_preview_filter_placeholder') })
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .textFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.isCompact) })
          .placeholderFont({ size: Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.isCompact) })
          .minFontScale(Tokens.typeMinScale('bodyUi'))
          .maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCapsule)
          .accessibilityText(tr('archive_preview_filter_placeholder'))
          .onFocus(() => { this.setFilterFocus(true); })
          .onBlur(() => { this.setFilterFocus(false); })
          .onChange((value: string) => { this.applyFilter(value); })
          .id('archive.preview.filter')
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.loading) {
        Column({ space: Tokens.spaceS }) {
          LoadingProgress().width(Tokens.touch).height(Tokens.touch)
          Text(tr('archive_preview_loading'))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('archive.preview.loading')
      } else if (this.listError) {
        this.fallbackCard(this.listError)
      } else if (this.selectedEntry) {
        this.entryDetailView(this.selectedEntry)
      } else if (this.listing) {
        this.treeHeader(this.listing)

        if (this.actionError) {
          Text(this.actionError)
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.danger)
            .width('100%')
        }

        if (this.flatRows.length === 0) {
          PersonaEmptyState({
            symbol: $r('sys.symbol.archivebox'),
            title: this.filterQuery.trim().length > 0
              ? formatArchiveString('archive_preview_filter_empty', [{ key: 'query', value: this.filterQuery.trim() }])
              : tr('archive_preview_empty_title'),
            message: this.filterQuery.trim().length > 0 ? '' : tr('archive_preview_empty_detail'),
            actionLabel: this.filterQuery.trim().length > 0 ? tr('archive_preview_filter_clear') : '',
            compact: this.isCompact,
            identity: 'archive.preview.empty',
            onAction: (): void => {
              if (this.filterQuery.trim().length > 0) this.applyFilter('');
            }
          })
          .layoutWeight(1)
        } else {
          List({ space: Tokens.spaceXs }) {
            ForEach(this.flatRows, (row: ArchiveFlatRow) => {
              ListItem() {
                this.treeRow(row)
              }
              .id('archive.preview.row.' + row.node.path)
            }, (row: ArchiveFlatRow) =>
              row.node.path +
              ':' + (row.node.dir ? (row.expanded ? 'do' : 'dc') : 'f') +
              ':' + (row.isFiltering ? 'q' : 't') +
              ':' + String(row.node.childCount) +
              ':' + (row.node.entry.encrypted ? 'e' : '') +
              (row.node.entry.symlink ? 's' : '') +
              (row.node.entry.sizeKnown ? 'k' : 'u') +
              ':' + String(row.node.entry.size))
          }
          .width('100%')
          .layoutWeight(1)
          .cachedCount(16)
          .scrollBar(BarState.Auto)
          .id('archive.preview.tree')
        }
      }
    }
    .width('100%')
    .layoutWeight(1)
    .id('archive.preview.root')
  }
}
