import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PersonaEmptyState } from './PersonaEmptyState';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type {
  AssistantSearchAnswer,
  AssistantSearchHit,
  AssistantSearchMergedRow,
  AssistantSearchScope,
  AssistantSearchSessionInput,
  RuntimeSessionSearchAnswer
} from '../core/AssistantSearch';
import {
  ARCHIVE_SEARCH_FEATURE,
  ASSISTANT_SEARCH_FEATURE,
  ASSISTANT_SEARCH_LIMIT,
  AssistantSearchDebouncer,
  RUNTIME_SEARCH_FEATURE,
  RUNTIME_SEARCH_PAGE_SIZE,
  assistantSearchPath,
  formatSearchSnippet,
  localAgentSearchMatches,
  localAssistantChatMatches,
  mergeAssistantSearchRows,
  parseAssistantSearchAnswer,
  parseRuntimeSessionSearchAnswer,
  runtimeAgentSearchPath
} from '../core/AssistantSearch';
import type { SearchTextPart } from '../core/PhoneSearchExcerpt';
import { phoneSearchExcerpt, searchHitRanges } from '../core/PhoneSearchExcerpt';
import type { ArchiveSearchHit } from '../core/OfflineArchiveSearch';
import type { LocalRagAnswer, LocalRagCitation, LocalRagEngineKind, VisualSearchHit } from '../core/LocalRagEngine';
import { herdrTabName } from '../core/SessionNaming';
import { ClientModel } from '../models/ClientModel';
import { sidebarConversationTitle } from '../models/AssistantRecentChats';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

interface BoundSearchInput extends AssistantSearchSessionInput {
  readonly row: ResourceRow;
}

@ComponentV2
export struct AssistantSearchSheet {
  @Require @Param model: ClientModel;
  @Param initialScope: AssistantSearchScope = 'chats';
  @Param initialQuery: string = '';
  @Event onOpen: (row: ResourceRow, itemId: string) => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private scope: AssistantSearchScope = 'chats';
  @Local private query: string = '';
  @Local private remoteAnswer: AssistantSearchAnswer | undefined = undefined;
  @Local private remoteAgentsAnswer: RuntimeSessionSearchAnswer | undefined = undefined;
  @Local private searchingRemote: boolean = false;
  @Local private remoteFailed: boolean = false;
  @Local private localArchiveHits: ArchiveSearchHit[] = [];
  @Local private ragAnswer: LocalRagAnswer | undefined = undefined;
  @Local private ragLoading: boolean = false;
  @Local private visualHits: VisualSearchHit[] = [];
  @Local private searchingVisual: boolean = false;
  @Local private pressedRowKey: string = '';

  private debouncer: AssistantSearchDebouncer = new AssistantSearchDebouncer();
  private runtimeSearchTimer: number = -1;
  private searchFieldController: TextInputController = new TextInputController();
  private mounted: boolean = false;
  private scheduleSeq: number = 0;
  private localSearchSeq: number = 0;
  private ragSeq: number = 0;
  private visualSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    this.scope = this.initialScope;
    this.query = this.initialQuery;
    this.scheduleLocalArchiveSearch();
    this.scheduleVisualSearch();
    this.scheduleRemoteSearch();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.scheduleSeq++;
    this.localSearchSeq++;
    this.ragSeq++;
    this.visualSeq++;
    this.debouncer.cancel();
    if (this.runtimeSearchTimer >= 0) {
      clearTimeout(this.runtimeSearchTimer);
      this.runtimeSearchTimer = -1;
    }
  }

  @Monitor('model', 'model.profile', 'model.connected', 'model.features')
  onOwnerChanged(): void {
    this.debouncer.cancel();
    if (this.runtimeSearchTimer >= 0) {
      clearTimeout(this.runtimeSearchTimer);
      this.runtimeSearchTimer = -1;
    }
    this.remoteAnswer = undefined;
    this.remoteAgentsAnswer = undefined;
    this.searchingRemote = false;
    this.remoteFailed = false;
    this.localArchiveHits = [];
    this.ragAnswer = undefined;
    this.ragLoading = false;
    this.visualHits = [];
    this.searchingVisual = false;
    this.ragSeq++;
    this.visualSeq++;
    this.scheduleLocalArchiveSearch();
    this.scheduleVisualSearch();
    this.scheduleRemoteSearch();
  }

  private scheduleLocalArchiveSearch(): void {
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const modelScope = owner.scope();
    const seq = ++this.localSearchSeq;
    const q = this.query.trim();
    if (!q || this.scope === 'visual' || typeof owner.searchLocalArchive !== 'function') {
      this.localArchiveHits = [];
      return;
    }
    const targetScope = this.scope;
    owner.searchLocalArchive(q, targetScope).then((hits: ArchiveSearchHit[]) => {
      if (!this.mounted || seq !== this.localSearchSeq || owner !== this.model || !owner.owns(generation, modelScope)) {
        return;
      }
      this.localArchiveHits = hits;
    }).catch(() => {
      if (!this.mounted || seq !== this.localSearchSeq) return;
      this.localArchiveHits = [];
    });
  }

  private scheduleVisualSearch(): void {
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const modelScope = owner.scope();
    const seq = ++this.visualSeq;
    const q = this.query.trim();
    if (this.scope !== 'visual' || !q || typeof owner.searchVisualArchive !== 'function') {
      this.visualHits = [];
      this.searchingVisual = false;
      return;
    }
    this.searchingVisual = true;
    owner.searchVisualArchive(q, 30).then((hits: VisualSearchHit[]) => {
      if (!this.mounted || seq !== this.visualSeq || owner !== this.model || !owner.owns(generation, modelScope) || this.scope !== 'visual') {
        return;
      }
      this.searchingVisual = false;
      this.visualHits = hits;
    }).catch(() => {
      if (!this.mounted || seq !== this.visualSeq) return;
      this.searchingVisual = false;
      this.visualHits = [];
    });
  }

  private askArchive(): void {
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const modelScope = owner.scope();
    const seq = ++this.ragSeq;
    const q = this.query.trim();
    const targetScope = this.scope;
    if (!q || targetScope === 'visual' || typeof owner.askLocalArchive !== 'function') {
      this.ragAnswer = undefined;
      this.ragLoading = false;
      return;
    }
    Haptics.tap();
    this.ragLoading = true;
    this.ragAnswer = undefined;
    owner.askLocalArchive(q, targetScope === 'agents' ? 'agents' : 'chats').then((answer: LocalRagAnswer) => {
      if (
        !this.mounted ||
        seq !== this.ragSeq ||
        owner !== this.model ||
        !owner.owns(generation, modelScope) ||
        this.scope !== targetScope ||
        this.query.trim() !== q
      ) {
        return;
      }
      this.ragLoading = false;
      this.ragAnswer = answer;
    }).catch(() => {
      if (!this.mounted || seq !== this.ragSeq) return;
      this.ragLoading = false;
      this.ragAnswer = undefined;
    });
  }

  private scheduleRemoteSearch(): void {
    const owner = this.model;
    const generation = owner.connectionGeneration();
    const modelScope = owner.scope();
    const seq = ++this.scheduleSeq;
    const hubKey = (owner.profile.id || 'demo') + '|' + (owner.profile.manager || '');
    const q = this.query.trim();
    const includeArchived = owner.features.includes(ARCHIVE_SEARCH_FEATURE);
    if (this.runtimeSearchTimer >= 0) {
      clearTimeout(this.runtimeSearchTimer);
      this.runtimeSearchTimer = -1;
    }
    if (!q || !owner.connected || this.scope === 'visual') {
      this.debouncer.cancel();
      this.remoteAnswer = undefined;
      this.remoteAgentsAnswer = undefined;
      this.searchingRemote = false;
      this.remoteFailed = false;
      return;
    }
    if (this.scope === 'agents') {
      this.debouncer.cancel();
      this.remoteAnswer = undefined;
      const supportsAgents = !owner.demo && owner.features.includes(RUNTIME_SEARCH_FEATURE);
      if (!supportsAgents) {
        this.remoteAgentsAnswer = undefined;
        this.searchingRemote = false;
        this.remoteFailed = false;
        return;
      }
      this.searchingRemote = true;
      this.remoteFailed = false;
      this.runtimeSearchTimer = setTimeout(() => {
        this.runtimeSearchTimer = -1;
        owner.repo().call(runtimeAgentSearchPath(q, RUNTIME_SEARCH_PAGE_SIZE, includeArchived)).then(
          (res: Record<string, Object>) => {
            if (!this.mounted || seq !== this.scheduleSeq || owner !== this.model || !owner.owns(generation, modelScope)) {
              return;
            }
            this.searchingRemote = false;
            const parsed = parseRuntimeSessionSearchAnswer(res);
            if (parsed) {
              this.remoteAgentsAnswer = parsed;
              this.remoteFailed = false;
            } else {
              this.remoteAgentsAnswer = undefined;
              this.remoteFailed = true;
            }
          },
          () => {
            if (!this.mounted || seq !== this.scheduleSeq || owner !== this.model || !owner.owns(generation, modelScope)) {
              return;
            }
            this.searchingRemote = false;
            this.remoteAgentsAnswer = undefined;
            this.remoteFailed = true;
          }
        );
      }, 200);
      return;
    }
    this.remoteAgentsAnswer = undefined;
    const supportsRemote = owner.demo || owner.features.includes(ASSISTANT_SEARCH_FEATURE);
    if (!supportsRemote || this.debouncer.isUnsupported(hubKey)) {
      this.debouncer.cancel();
      this.remoteAnswer = undefined;
      this.searchingRemote = false;
      this.remoteFailed = false;
      return;
    }
    this.searchingRemote = true;
    this.remoteFailed = false;
    const scheduled = this.debouncer.schedule({
      query: q,
      scope: this.scope,
      connected: owner.connected,
      supportsRemote,
      hubKey,
      fetcher: async (term: string): Promise<AssistantSearchAnswer> => {
        const res = await owner.repo().call(assistantSearchPath(term, ASSISTANT_SEARCH_LIMIT, includeArchived));
        return parseAssistantSearchAnswer(res);
      },
      onResult: (answeredQuery: string, answer: AssistantSearchAnswer | undefined, failed: boolean) => {
        if (!this.mounted || seq !== this.scheduleSeq || owner !== this.model || !owner.owns(generation, modelScope)) {
          return;
        }
        this.searchingRemote = false;
        if (answeredQuery === this.query.trim()) {
          this.remoteAnswer = answer;
          this.remoteFailed = failed;
        }
      }
    });
    if (!scheduled) {
      this.searchingRemote = false;
    }
  }

  private toChatInput(row: ResourceRow): BoundSearchInput {
    const data = row.data();
    const sid = row.session || row.id;
    const isMain = !!this.model.mainId && sid === this.model.mainId &&
      (!this.model.mainMachineId || row.machine === this.model.mainMachineId);
    return {
      row,
      id: row.id,
      session_id: sid,
      machine_id: row.machine,
      title: isMain ? tr('main_chat') : sidebarConversationTitle(row, tr),
      last_text: Wire.text(data, 'last_text') || row.detail,
      updated_at: Wire.text(data, 'updated_at', Wire.text(data, 'created_at')),
      archived: Wire.bool(data, 'archived'),
      assistant: true,
      main: isMain
    };
  }

  private toAgentInput(row: ResourceRow): BoundSearchInput {
    const data = row.data();
    const sid = row.session || row.id;
    const preferTab = this.model.directoryOwnerFor(row)?.useHerdrTabName ?? this.model.useHerdrTabName;
    return {
      row,
      id: row.id,
      session_id: sid,
      machine_id: row.machine,
      title: row.title || tr('agent_untitled'),
      herdr_tab_name: herdrTabName(data),
      prefer_herdr_tab: preferTab,
      last_text: Wire.text(data, 'last_text') || row.detail,
      updated_at: Wire.text(data, 'updated_at', Wire.text(data, 'last_at')),
      archived: Wire.bool(data, 'archived'),
      assistant: Wire.bool(data, 'assistant'),
      is_subagent: Wire.bool(data, 'is_subagent'),
      cwd: Wire.text(data, 'cwd') || row.path,
      branch: Wire.text(data, 'git_branch') || Wire.text(data, 'branch'),
      machine_name: this.model.machineName(row.machine) || row.machine,
      state: row.state || Wire.text(data, 'status')
    };
  }

  @Computed get chatResults(): AssistantSearchMergedRow<BoundSearchInput>[] {
    const known = this.model.conversations.map((row: ResourceRow) => this.toChatInput(row));
    const local = localAssistantChatMatches(known, this.query);
    if (!this.remoteAnswer) {
      return mergeAssistantSearchRows(local, this.remoteAnswer, known);
    }
    const augmentedKnown = known.slice();
    const seenIds = new Set<string>(known.map((item: BoundSearchInput) => (item.machine_id || '') + '|' + (item.session_id || item.id)));
    for (const res of this.remoteAnswer.results) {
      const k = res.machine_id + '|' + res.session_id;
      if (seenIds.has(k)) continue;
      seenIds.add(k);
      const data = Wire.payload(
        ['id', 'session_id', 'machine_id', 'title', 'archived'],
        [res.session_id, res.session_id, res.machine_id, res.title, res.archived]
      );
      if (res.archive_source) {
        data['archive_source'] = Wire.payload(
          ['kind', 'action', 'client', 'device', 'tool', 'extension'],
          [res.archive_source.kind, res.archive_source.action || '', res.archive_source.client || '',
            res.archive_source.device || '', res.archive_source.tool || '', res.archive_source.extension || '']
        );
      }
      const row = ResourceRow.from(data, 'conversation');
      row.group = this.model.profile.id;
      row.manager = this.model.profile.manager;
      augmentedKnown.push(this.toChatInput(row));
    }
    return mergeAssistantSearchRows(local, this.remoteAnswer, augmentedKnown);
  }

  @Computed get agentResults(): BoundSearchInput[] {
    const pool = this.model.directoryReady && this.model.directorySessions.length
      ? this.model.directorySessions
      : this.model.sessions;
    const inputs = pool.map((row: ResourceRow) => this.toAgentInput(row));
    const local = localAgentSearchMatches(inputs, this.query);
    if (!this.remoteAgentsAnswer || !this.query.trim()) {
      return local;
    }
    const merged: BoundSearchInput[] = [];
    const seen = new Set<string>();
    for (const hit of this.remoteAgentsAnswer.hits) {
      const key = hit.machine_id + '|' + hit.session_id;
      if (seen.has(key)) continue;
      seen.add(key);
      const existing = pool.find((r: ResourceRow) => r.machine === hit.machine_id && (r.session || r.id) === hit.session_id);
      const row = !hit.archived && existing ? existing : this.model.mergeArchivedSearchRow(hit);
      const evText = hit.evidence ? (hit.evidence.before + hit.evidence.match + hit.evidence.after) : '';
      merged.push({
        row,
        id: hit.session_id,
        session_id: hit.session_id,
        machine_id: hit.machine_id,
        title: hit.title || row.title || tr('agent_untitled'),
        herdr_tab_name: hit.herdr_tab_name,
        prefer_herdr_tab: this.model.directoryOwnerFor(row)?.useHerdrTabName ?? this.model.useHerdrTabName,
        last_text: evText || hit.last_text || row.detail,
        updated_at: hit.updated_at,
        archived: hit.archived,
        archive_source: hit.archive_source,
        assistant: false,
        is_subagent: hit.is_subagent,
        cwd: hit.cwd || row.path,
        branch: hit.branch,
        machine_name: this.model.machineName(hit.machine_id) || hit.machine_id,
        state: hit.state
      });
    }
    for (const item of local) {
      const key = item.machine_id + '|' + (item.session_id || item.id);
      if (!seen.has(key)) {
        seen.add(key);
        merged.push(item);
      }
    }
    return merged;
  }

  private agentDisplayTitle(input: BoundSearchInput): string {
    if (input.prefer_herdr_tab && input.herdr_tab_name) return input.herdr_tab_name;
    return input.title || tr('agent_untitled');
  }

  private agentStateTone(rawState: string | undefined): PersonaStatusTone {
    const s = (rawState || '').trim().toLowerCase();
    if (s === 'needs_you' || s === 'blocked') return 'needs';
    if (s === 'working' || s === 'running') return 'working';
    if (s === 'unread' || s === 'done') return 'unread';
    return 'neutral';
  }

  private agentStateLabel(rawState: string | undefined): string {
    const s = (rawState || '').trim().toLowerCase();
    if (s === 'needs_you' || s === 'blocked') return tr('needs_you');
    if (s === 'working' || s === 'running') return tr('working');
    if (s === 'unread' || s === 'done') return tr('agent_group_unread');
    return tr('idle');
  }

  private selectScope(next: AssistantSearchScope): void {
    if (this.scope === next) return;
    Haptics.selection();
    this.scope = next;
    this.localArchiveHits = [];
    this.visualHits = [];
    this.ragAnswer = undefined;
    this.ragLoading = false;
    this.searchingVisual = false;
    this.ragSeq++;
    this.visualSeq++;
    this.scheduleLocalArchiveSearch();
    this.scheduleVisualSearch();
    this.scheduleRemoteSearch();
  }

  private openChat(row: ResourceRow, hit: AssistantSearchHit | undefined): void {
    Haptics.tap();
    this.onClose();
    this.onOpen(row, hit ? hit.item_id : '');
  }

  private openAgent(row: ResourceRow): void {
    Haptics.tap();
    this.onClose();
    this.onOpen(row, '');
  }

  private hitSnippetParts(hit: AssistantSearchHit): SearchTextPart[] {
    const formatted = formatSearchSnippet(hit.snippet, hit.ranges);
    return phoneSearchExcerpt(formatted.text, searchHitRanges(formatted.ranges), this.env.fontScale);
  }

  private archiveKindLabel(hit: ArchiveSearchHit): string {
    if (hit.kind === 'knowledge') return tr('offline_archive_kind_knowledge');
    if (hit.kind === 'message') return tr('offline_archive_kind_message');
    return tr('offline_archive_kind_chat');
  }

  private archiveSnippetParts(hit: ArchiveSearchHit): SearchTextPart[] {
    return phoneSearchExcerpt(hit.snippet, hit.ranges, this.env.fontScale);
  }

  private clearSearchQuery(): void {
    this.query = '';
    this.ragAnswer = undefined;
    this.ragLoading = false;
    this.ragSeq++;
    this.visualSeq++;
    this.scheduleLocalArchiveSearch();
    this.scheduleVisualSearch();
    this.scheduleRemoteSearch();
  }

  private openArchiveHit(hit: ArchiveSearchHit): void {
    const row = this.model.rowFromArchiveHit(hit);
    if (!row) return;
    Haptics.tap();
    this.onClose();
    this.onOpen(row, hit.kind === 'message' ? hit.refId : '');
  }

  private openRagCitation(citation: LocalRagCitation): void {
    const row = this.model.rowFromRagCitation(citation);
    if (!row) return;
    Haptics.tap();
    this.onClose();
    this.onOpen(row, citation.kind === 'message' ? citation.itemId : '');
  }

  private openVisualHit(hit: VisualSearchHit): void {
    const row = this.model.rowFromVisualHit(hit);
    if (!row) return;
    Haptics.tap();
    this.onClose();
    this.onOpen(row, hit.itemId);
  }

  private ragEngineLabel(engine: LocalRagEngineKind): string {
    if (engine === 'rag_kit') return tr('local_rag_engine_rag_kit');
    if (engine === 'local_chat_model') return tr('local_rag_engine_local_model');
    return tr('local_rag_engine_extractive');
  }

  private ragEngineTone(engine: LocalRagEngineKind): PersonaStatusTone {
    if (engine === 'rag_kit' || engine === 'local_chat_model') return 'ai';
    return 'teal';
  }

  private currentRagEngine(): LocalRagEngineKind {
    if (this.ragAnswer) return this.ragAnswer.engine;
    if (typeof this.model.getLocalAiDiagnostics === 'function') {
      return this.model.getLocalAiDiagnostics().ai.activeRagEngine;
    }
    return 'extractive_fallback';
  }

  @Builder ragAnswerCard() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph($r('sys.symbol.wand_and_stars'))
            .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.ai])
        }
        .width(Tokens.controlCompact)
        .height(Tokens.controlCompact)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(Colors.aiWash)
        .flexShrink(0)

        Column({ space: Tokens.spaceXxs }) {
          Text(tr('local_rag_ask_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          PersonaStatusPill({
            tone: this.ragEngineTone(this.currentRagEngine()),
            label: this.ragEngineLabel(this.currentRagEngine())
          })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Button(tr('local_rag_ask_button'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .enabled(!this.ragLoading)
          .onClick(() => this.askArchive())
          .id('assistant.search.rag.ask')
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.ragLoading) {
        Row({ space: Tokens.spaceS }) {
          LoadingProgress().width(16).height(16).color(Colors.ai)
          Text(tr('local_rag_thinking'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      } else if (this.ragAnswer) {
        if (this.ragAnswer.redactionCount > 0) {
          PersonaStatusPill({
            tone: 'teal',
            label: tr('local_rag_redacted_badge').replace('{count}', String(this.ragAnswer.redactionCount))
          })
        }

        Text(this.ragAnswer.answer || tr('local_rag_empty_answer'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(this.ragAnswer.answer ? Colors.ink : Colors.secondary)
          .width('100%')
          .id('assistant.search.rag.answer')

        if (this.ragAnswer.citations.length > 0) {
          PersonaSectionLabel({ text: tr('local_rag_sources_label') })
          Flex({
            wrap: FlexWrap.Wrap,
            space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
          }) {
            ForEach(
              this.ragAnswer.citations,
              (cit: LocalRagCitation) => {
                Button({ type: ButtonType.Capsule }) {
                  Text(`[${cit.index}] ${cit.title}`)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.link)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
                .constraintSize({ minHeight: Tokens.controlCompact })
                .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                .backgroundColor(Colors.needsWash)
                .responseRegion(ButtonStyles.barTouchRegion(Tokens.controlCompact))
                .onClick(() => this.openRagCitation(cit))
                .id('assistant.search.rag.cite.' + String(cit.index))
              },
              (cit: LocalRagCitation) => cit.scope + ':' + String(cit.index) + ':' + cit.targetKey + ':' + cit.itemId
            )
          }
          .width('100%')
        }
      }
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .alignItems(HorizontalAlign.Start)
    .id('assistant.search.rag.card')
  }

  @Builder visualHitRow(hit: VisualSearchHit) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph($r('sys.symbol.picture_on_square'))
            .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.teal])
        }
        .width(Tokens.controlCompact)
        .height(Tokens.controlCompact)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(Colors.tealWash)
        .flexShrink(0)

        Column({ space: Tokens.spaceXxs }) {
          Row({ space: Tokens.spaceXs }) {
            Text(hit.title || hit.imagePath)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            PersonaStatusPill({
              tone: hit.source === 'vision_kit' ? 'ai' : 'neutral',
              label: tr(hit.source === 'vision_kit' ? 'local_vision_source_kit' : 'local_vision_source_fallback')
            })
          }.width('100%')

          Text(hit.snippet || hit.imagePath)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        SymbolGlyph(Symbols.expand)
          .fontSize('12vp')
          .fontColor([Colors.tertiary])
          .flexShrink(0)
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlTouch })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(0)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .onClick(() => this.openVisualHit(hit))
    .id('assistant.search.visual.' + (hit.itemId || hit.imagePath))
  }

  @Builder localArchiveRow(hit: ArchiveSearchHit) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph(hit.kind === 'knowledge' ? $r('sys.symbol.doc_text') : Symbols.persona)
            .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.link])
        }
        .width(Tokens.controlCompact)
        .height(Tokens.controlCompact)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(Colors.needsWash)
        .flexShrink(0)

        Column({ space: Tokens.spaceXxs }) {
          Row({ space: Tokens.spaceXs }) {
            Text(hit.title || hit.refId)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            PersonaStatusPill({ tone: 'neutral', label: this.archiveKindLabel(hit) })
          }.width('100%')

          if (hit.snippet) {
            Text() {
              ForEach(
                this.archiveSnippetParts(hit),
                (part: SearchTextPart) => {
                  Span(part.text)
                    .fontWeight(part.matched ? FontWeight.Bold : FontWeight.Normal)
                    .fontColor(part.matched ? Colors.link : Colors.secondary)
                },
                (part: SearchTextPart, idx: number) => `${idx}:${part.matched ? 1 : 0}:${part.text}`
              )
            }
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        SymbolGlyph(Symbols.expand)
          .fontSize('12vp')
          .fontColor([Colors.tertiary])
          .flexShrink(0)
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlTouch })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(0)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .onClick(() => this.openArchiveHit(hit))
    .id('assistant.search.archive.' + hit.kind + '.' + hit.refId)
  }

  @Builder scopeSwitch() {
    Row({ space: Tokens.spaceXs }) {
      Button(tr('assistant_search_scope_chats'), { type: ButtonType.Capsule })
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
        .fontWeight(this.scope === 'chats' ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.scope === 'chats' ? Colors.ink : Colors.secondary)
        .backgroundColor(this.scope === 'chats' ? Colors.sheetCard : Color.Transparent)
        .accessibilitySelected(this.scope === 'chats')
        .onClick(() => this.selectScope('chats'))
        .id('assistant.search.scope.chats')

      Button(tr('agents'), { type: ButtonType.Capsule })
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
        .fontWeight(this.scope === 'agents' ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.scope === 'agents' ? Colors.ink : Colors.secondary)
        .backgroundColor(this.scope === 'agents' ? Colors.sheetCard : Color.Transparent)
        .accessibilitySelected(this.scope === 'agents')
        .onClick(() => this.selectScope('agents'))
        .id('assistant.search.scope.agents')

      Button(tr('local_vision_scope_photos'), { type: ButtonType.Capsule })
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
        .fontWeight(this.scope === 'visual' ? FontWeight.Bold : FontWeight.Medium)
        .fontColor(this.scope === 'visual' ? Colors.ink : Colors.secondary)
        .backgroundColor(this.scope === 'visual' ? Colors.sheetCard : Color.Transparent)
        .accessibilitySelected(this.scope === 'visual')
        .onClick(() => this.selectScope('visual'))
        .id('assistant.search.scope.visual')
    }
    .width('100%')
    .padding(Tokens.spaceXs)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusCapsule)
  }

  @Builder searchField() {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph(Symbols.search)
        .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
        .fontColor([Colors.secondary])
      TextInput({
        text: this.query,
        controller: this.searchFieldController,
        placeholder: tr(
          this.scope === 'chats'
            ? 'flow_search_chats'
            : this.scope === 'visual'
              ? 'local_vision_search_placeholder'
              : 'search_sessions'
        )
      })
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlBar - Tokens.spaceXs })
        .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .backgroundColor(Color.Transparent)
        .padding({ left: 0, right: 0 })
        .enterKeyType(EnterKeyType.Search)
        .defaultFocus(true)
        .onChange((value: string) => {
          this.query = value;
          this.ragAnswer = undefined;
          this.ragLoading = false;
          this.ragSeq++;
          this.scheduleLocalArchiveSearch();
          this.scheduleVisualSearch();
          this.scheduleRemoteSearch();
        })
        .id('assistant.search.field')

      if (this.query.length > 0) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('close'))
            .fontSize('13vp')
            .fontColor([Colors.secondary])
        }
        .width(28)
        .height(28)
        .padding(0)
        .backgroundColor(Colors.control)
        .responseRegion(ButtonStyles.touchRegion(28))
        .accessibilityText(tr('clear'))
        .onClick(() => {
          Haptics.tap();
          this.clearSearchQuery();
        })
        .id('assistant.search.clear')
      }
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
    .backgroundColor(Colors.sheetCard)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCard
    })
    .alignItems(VerticalAlign.Center)
  }

  @Builder chatRow(entry: AssistantSearchMergedRow<BoundSearchInput>) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph(entry.session.main ? $r('sys.symbol.house') : Symbols.persona)
            .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([entry.session.main ? Colors.link : Colors.secondary])
        }
        .width(Tokens.controlCompact)
        .height(Tokens.controlCompact)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(entry.session.main ? Colors.needsWash : Colors.control)
        .flexShrink(0)

        Column({ space: Tokens.spaceXxs }) {
          Row({ space: Tokens.spaceXs }) {
            Text(entry.session.title)
              .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi'))
              .maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            if (entry.session.archived) {
              PersonaStatusPill({ tone: 'neutral', label: tr('phone_chat_archived') })
            }
          }.width('100%')

          if (entry.hit && entry.hit.snippet) {
            Text() {
              ForEach(
                this.hitSnippetParts(entry.hit),
                (part: SearchTextPart) => {
                  Span(part.text)
                    .fontWeight(part.matched ? FontWeight.Bold : FontWeight.Normal)
                    .fontColor(part.matched ? Colors.link : Colors.secondary)
                },
                (part: SearchTextPart, idx: number) => `${idx}:${part.matched ? 1 : 0}:${part.text}`
              )
            }
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .id('assistant.search.snippet')
          } else if (entry.session.last_text) {
            Text(entry.session.last_text)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        SymbolGlyph(Symbols.expand)
          .fontSize('12vp')
          .fontColor([Colors.tertiary])
          .flexShrink(0)
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlTouch })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(0)
    .backgroundColor(this.pressedRowKey === entry.session.row.key() ? Colors.pressOverlay : Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .onTouch((event: TouchEvent) => {
      const k = entry.session.row.key();
      if (event.type === TouchType.Down) this.pressedRowKey = k;
      else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
        if (this.pressedRowKey === k) this.pressedRowKey = '';
      }
    })
    .onClick(() => this.openChat(entry.session.row, entry.hit))
    .id('assistant.search.chat.' + entry.session.session_id)
  }

  @Builder agentRow(item: BoundSearchInput) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph(Symbols.agent)
            .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.secondary])
        }
        .width(Tokens.controlCompact)
        .height(Tokens.controlCompact)
        .borderRadius(Tokens.radiusControl)
        .backgroundColor(Colors.control)
        .flexShrink(0)

        Column({ space: Tokens.spaceXxs }) {
          Text(this.agentDisplayTitle(item))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })

          Text([item.machine_name, item.branch, item.last_text || item.cwd].filter((s: string | undefined) => !!s).join(' · '))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        PersonaStatusPill({
          tone: item.archived ? 'neutral' : this.agentStateTone(item.state),
          label: item.archived ? tr('phone_chat_archived') : this.agentStateLabel(item.state)
        })
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlTouch })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(0)
    .backgroundColor(this.pressedRowKey === item.row.key() ? Colors.pressOverlay : Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .onTouch((event: TouchEvent) => {
      const k = item.row.key();
      if (event.type === TouchType.Down) this.pressedRowKey = k;
      else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
        if (this.pressedRowKey === k) this.pressedRowKey = '';
      }
    })
    .onClick(() => this.openAgent(item.row))
    .id('assistant.search.agent.' + item.session_id)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('assistant_full_search_title'),
        closeIdentity: 'assistant.search.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Column({ space: Tokens.spaceM }) {
        this.scopeSwitch()
        this.searchField()

        if (this.scope === 'visual') {
          Row({ space: Tokens.spaceS }) {
            PersonaSectionLabel({
              text: this.query.trim()
                ? tr('local_vision_count').replace('{count}', String(this.visualHits.length))
                : tr('local_vision_section_title')
            })
            if (this.searchingVisual) {
              LoadingProgress().width(16).height(16).color(Colors.teal)
            }
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          if (this.visualHits.length === 0) {
            Column() {
              PersonaEmptyState({
                symbol: $r('sys.symbol.picture_on_square'),
                title: this.query.trim() ? tr('local_vision_empty_title') : tr('local_vision_empty_prompt_title'),
                message: this.query.trim() ? tr('local_vision_empty_hint') : tr('local_vision_empty_prompt_hint'),
                actionLabel: this.query.trim() ? tr('craft_empty_clear_search') : '',
                identity: 'assistant.search.visual.empty',
                onAction: () => {
                  this.clearSearchQuery();
                }
              })
            }
            .width('100%')
            .layoutWeight(1)
            .justifyContent(FlexAlign.Center)
            .alignItems(HorizontalAlign.Center)
          } else {
            List({ space: Tokens.spaceS }) {
              ForEach(this.visualHits, (hit: VisualSearchHit) => {
                ListItem() {
                  this.visualHitRow(hit)
                }
              }, (hit: VisualSearchHit) => hit.scope + ':' + hit.imagePath + ':' + hit.itemId)
            }
            .width('100%')
            .layoutWeight(1)
            .scrollBar(BarState.Auto)
            .onScrollStart(() => this.searchFieldController.stopEditing())
          }
        } else if (this.scope === 'chats') {
          if (this.query.trim()) {
            this.ragAnswerCard()
          }
          Row({ space: Tokens.spaceS }) {
            PersonaSectionLabel({
              text: this.query.trim()
                ? tr('phone_search_conversation_count').replace('{count}', String(this.chatResults.length))
                : tr('recent')
            })
            if (this.searchingRemote) {
              LoadingProgress().width(16).height(16).color(Colors.link)
            }
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          if (this.chatResults.length === 0 && (!this.query.trim() || this.localArchiveHits.length === 0)) {
            Column() {
              PersonaEmptyState({
                symbol: Symbols.search,
                title: this.query.trim() ? tr('craft_empty_search_title') : tr('craft_empty_search_prompt_title'),
                message: this.query.trim() ? tr('craft_empty_search_hint') : tr('craft_empty_search_prompt_hint'),
                actionLabel: this.query.trim() ? tr('craft_empty_clear_search') : '',
                identity: 'assistant.search.empty',
                onAction: () => {
                  this.clearSearchQuery();
                }
              })
            }
            .width('100%')
            .layoutWeight(1)
            .justifyContent(FlexAlign.Center)
            .alignItems(HorizontalAlign.Center)
          } else {
            List({ space: Tokens.spaceS }) {
              if (this.query.trim() && this.localArchiveHits.length > 0) {
                ListItem() {
                  PersonaSectionLabel({ text: tr('offline_archive_section_title') })
                    .padding({ top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
                }
                .id('assistant.search.archive.header')
                ForEach(this.localArchiveHits, (hit: ArchiveSearchHit) => {
                  ListItem() {
                    this.localArchiveRow(hit)
                  }
                }, (hit: ArchiveSearchHit) => hit.scope + ':' + hit.kind + ':' + hit.chatKey + ':' + hit.refId)
              }

              ForEach(this.chatResults, (entry: AssistantSearchMergedRow<BoundSearchInput>) => {
                ListItem() {
                  this.chatRow(entry)
                }
              }, (entry: AssistantSearchMergedRow<BoundSearchInput>) =>
                entry.session.row.key() + ':' + (entry.hit?.item_id || '') + ':' + (entry.hit?.snippet || ''))

              if (this.remoteAnswer?.partial || this.remoteFailed) {
                ListItem() {
                  Text(tr(this.remoteFailed ? 'flow_search_local' : 'flow_search_partial'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceM })
                }
              }
            }
            .width('100%')
            .layoutWeight(1)
            .scrollBar(BarState.Auto)
            .onScrollStart(() => this.searchFieldController.stopEditing())
          }
        } else {
          if (this.query.trim()) {
            this.ragAnswerCard()
          }
          Row({ space: Tokens.spaceS }) {
            PersonaSectionLabel({
              text: this.query.trim()
                ? tr('project_agent_count').replace('{count}', String(this.agentResults.length))
                : tr('recent')
            })
            if (this.searchingRemote) {
              LoadingProgress().width(16).height(16).color(Colors.link)
            }
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          if (this.agentResults.length === 0 && (!this.query.trim() || this.localArchiveHits.length === 0)) {
            Column() {
              PersonaEmptyState({
                symbol: Symbols.search,
                title: this.query.trim() ? tr('craft_empty_search_title') : tr('craft_empty_search_prompt_title'),
                message: this.query.trim() ? tr('craft_empty_search_hint') : tr('craft_empty_search_prompt_hint'),
                actionLabel: this.query.trim() ? tr('craft_empty_clear_search') : '',
                identity: 'assistant.search.empty',
                onAction: () => {
                  this.clearSearchQuery();
                }
              })
            }
            .width('100%')
            .layoutWeight(1)
            .justifyContent(FlexAlign.Center)
            .alignItems(HorizontalAlign.Center)
          } else {
            List({ space: Tokens.spaceS }) {
              if (this.query.trim() && this.localArchiveHits.length > 0) {
                ListItem() {
                  PersonaSectionLabel({ text: tr('offline_archive_section_title') })
                    .padding({ top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
                }
                .id('assistant.search.archive.header')
                ForEach(this.localArchiveHits, (hit: ArchiveSearchHit) => {
                  ListItem() {
                    this.localArchiveRow(hit)
                  }
                }, (hit: ArchiveSearchHit) => hit.scope + ':' + hit.kind + ':' + hit.chatKey + ':' + hit.refId)
              }

              ForEach(this.agentResults, (item: BoundSearchInput) => {
                ListItem() {
                  this.agentRow(item)
                }
              }, (item: BoundSearchInput) => item.row.key() + ':' + item.title + ':' + (item.state || '') + ':' + (item.archived ? 'archived' : 'live'))

              if (this.remoteAgentsAnswer?.has_more || this.remoteFailed) {
                ListItem() {
                  Text(tr(this.remoteFailed ? 'flow_search_local' : 'flow_search_partial'))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceM })
                }
              }
            }
            .width('100%')
            .layoutWeight(1)
            .scrollBar(BarState.Auto)
            .onScrollStart(() => this.searchFieldController.stopEditing())
          }
        }
      }
      .width('100%')
      .layoutWeight(1)
      .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceL })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('assistant.search.sheet')
  }
}
