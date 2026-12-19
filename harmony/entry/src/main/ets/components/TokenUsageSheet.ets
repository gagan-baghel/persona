import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import {
  adaptiveHeatmapWeeksForWidth,
  adaptiveUsageDaysForWidth,
  buildModelStackedColumns,
  buildProjectActivityBars,
  buildRecentHourlyActivity,
  buildTokenHeatmap,
  cacheHitRatePercent,
  emptyUsageTokens,
  evaluateUsagePace,
  formatAgentDisplayName,
  formatLauncherDisplayName,
  formatSharePercent,
  hasUsageModels,
  parseUsageDaysResponse,
  parseUsageHoursResponse,
  parseUsageProjectDetailResponse,
  parseUsageProjectsResponse,
  rankAgentShares,
  rankMachineShares,
  rankProjectsForRange,
  rankUsageParts,
  rankUsagePlaces,
  selectProjectBreakdown,
  sumLastDaysTokens,
  summarizeProjectGroupSplit,
  summarizeUsageModels,
  TokenFormat,
  USAGE_DAYS_WIDE,
  usageDaysPathForWidth
} from '../core/TokenUsage';
import type {
  ActivityBarItem,
  HeatmapCell,
  HeatmapMonthLabel,
  HourlyActivitySummary,
  ProjectGroupSplitSummary,
  RankedUsagePart,
  RankedUsagePlace,
  RankedUsageProject,
  TokenHeatmapGrid,
  UsageDaysResponse,
  UsageHoursResponse,
  UsageModelChartData,
  UsageModelRowItem,
  UsageModelSlotMeta,
  UsageModelsSplitSummary,
  UsageModelStackedColumn,
  UsageModelStackedSegment,
  UsagePaceSummary,
  UsageProject,
  UsageProjectBreakdown,
  UsageProjectDetailResponse,
  UsageProjectRangeKey,
  UsageProjectsResponse,
  UsageTokens
} from '../core/TokenUsage';
import { createDemoResourcesSnapshot } from '../core/ResourcesCore';
import { ClientModel } from '../models/ClientModel';
import { Wire } from '../models/Wire';
import { HttpFailure } from '../platform/HubTransport';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct TokenUsageSheet {
  @Require @Param model: ClientModel;
  @Param embedded: boolean = false;
  @Event onClose: () => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = true;
  @Local private unsupported: boolean = false;
  @Local private loadError: string = '';
  @Local private daysData: UsageDaysResponse | undefined = undefined;
  @Local private hoursData: UsageHoursResponse | undefined = undefined;
  @Local private projectsData: UsageProjectsResponse | undefined = undefined;
  @Local private heatmap: TokenHeatmapGrid = { weeks: 0, columns: [], months: [], todayCell: null };
  @Local private pickedDate: string = '';
  @Local private projectRange: UsageProjectRangeKey = '7d';
  @Local private splitAxis: 'project' | 'model' = 'project';
  @Local private otherModelsExpanded: boolean = false;
  @Local private selectedModelKey: string = '';
  @Local private selectedProject: UsageProject | undefined = undefined;
  @Local private projectDetail: UsageProjectDetailResponse | undefined = undefined;
  @Local private detailLoading: boolean = false;
  @Local private detailError: string = '';
  @Local private pickedHourId: string = '';
  @Local private pickedProjectBarId: string = '';
  @Local private launcherNames: Record<string, string> = {};
  @Local private paneWidth: number = 0;
  @Local private fetchedRangeDays: number = 140;
  private loadSerial: number = 0;
  private detailSerial: number = 0;
  private pendingWidthReload: boolean = false;

  @Computed get isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }

  aboutToAppear(): void {
    this.loadAll().catch(() => undefined);
  }

  @Monitor('model.connected', 'model.profile', 'model.demo')
  onModelConnectionOrDemoChanged(): void {
    this.selectedProject = undefined;
    this.projectDetail = undefined;
    this.selectedModelKey = '';
    this.loadAll().catch(() => undefined);
  }

  @Monitor('paneWidth')
  onPaneWidthChanged(): void {
    if (this.paneWidth <= 0) return;
    const desiredDays = adaptiveUsageDaysForWidth(this.paneWidth);
    if (this.daysData) {
      this.heatmap = buildTokenHeatmap(this.daysData.days, adaptiveHeatmapWeeksForWidth(this.paneWidth));
    }
    if (desiredDays !== this.fetchedRangeDays) {
      if (this.loading) {
        this.pendingWidthReload = true;
      } else {
        this.pendingWidthReload = false;
        this.loadAll().catch(() => undefined);
      }
    }
  }

  private is404(err: Object): boolean {
    if (err instanceof HttpFailure) {
      return err.status === 404;
    }
    const rec = err as Record<string, Object>;
    return typeof rec['status'] === 'number' && rec['status'] === 404;
  }

  private async loadAll(): Promise<void> {
    const serial = ++this.loadSerial;
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    if (!owner.profile.id || (!owner.connected && !owner.demo)) {
      this.loading = false;
      this.loadError = 'offline';
      return;
    }
    this.loading = true;
    this.loadError = '';
    this.unsupported = false;
    if (owner.demo) {
      const targetWidth = this.paneWidth > 0 ? this.paneWidth : (this.env.isCompactSlab ? 360 : 720);
      const demo = createDemoResourcesSnapshot();
      this.daysData = demo.daysData;
      this.hoursData = demo.hoursData;
      this.projectsData = demo.projectsData;
      this.heatmap = buildTokenHeatmap(demo.daysData.days, adaptiveHeatmapWeeksForWidth(targetWidth));
      this.loading = false;
      this.pendingWidthReload = false;
      return;
    }
    try {
      const repo = owner.repo();
      const targetWidth = this.paneWidth > 0 ? this.paneWidth : (this.env.isCompactSlab ? 360 : 720);
      const requestedDays = adaptiveUsageDaysForWidth(targetWidth);
      this.fetchedRangeDays = requestedDays;
      const daysPromise = repo.call(usageDaysPathForWidth(targetWidth));
      const hoursPromise = repo.call('/api/v1/usage/hours?days=7').catch((err: Object): Record<string, Object> => {
        if (this.is404(err)) return {};
        return {};
      });
      const projectsPromise = repo.call('/api/v1/usage/projects').catch((): Record<string, Object> => ({}));

      const rawDays = await daysPromise;
      if (serial !== this.loadSerial || !owner.owns(generation, scope)) return;
      const parsedDays = parseUsageDaysResponse(rawDays);
      this.daysData = parsedDays;
      this.heatmap = buildTokenHeatmap(parsedDays.days, adaptiveHeatmapWeeksForWidth(targetWidth));

      const rawHours = await hoursPromise;
      if (serial !== this.loadSerial || !owner.owns(generation, scope)) return;
      if (Object.keys(rawHours).length > 0) {
        this.hoursData = parseUsageHoursResponse(rawHours);
      } else {
        this.hoursData = undefined;
      }

      const rawProjects = await projectsPromise;
      if (serial !== this.loadSerial || !owner.owns(generation, scope)) return;
      if (Object.keys(rawProjects).length > 0) {
        const parsedProjects = parseUsageProjectsResponse(rawProjects);
        this.projectsData = parsedProjects.ranges.length > 0 ? parsedProjects : undefined;
      } else {
        this.projectsData = undefined;
      }
      this.loading = false;
      if (this.pendingWidthReload && this.paneWidth > 0 && adaptiveUsageDaysForWidth(this.paneWidth) !== this.fetchedRangeDays) {
        this.pendingWidthReload = false;
        this.loadAll().catch(() => undefined);
      } else {
        this.pendingWidthReload = false;
      }
    } catch (err) {
      if (serial !== this.loadSerial || !owner.owns(generation, scope)) return;
      this.loading = false;
      this.pendingWidthReload = false;
      if (this.is404(err as Object)) {
        this.unsupported = true;
        this.loadError = '';
      } else {
        this.loadError = 'failed';
      }
    }
  }

  private async openProject(project: UsageProject): Promise<void> {
    Haptics.tap();
    this.selectedProject = project;
    this.projectDetail = undefined;
    this.pickedProjectBarId = '';
    this.detailError = '';
    this.detailLoading = true;
    const serial = ++this.detailSerial;
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    try {
      const repo = owner.repo();
      const detailPromise = repo.call('/api/v1/usage/projects/detail?key=' + encodeURIComponent(project.key));
      const launchersPromise = Object.keys(this.launcherNames).length === 0
        ? repo.call('/api/v1/launchers').catch((): Record<string, Object> => ({}))
        : Promise.resolve({} as Record<string, Object>);
      const raw = await detailPromise;
      const rawLaunchers = await launchersPromise;
      if (serial !== this.detailSerial || !owner.owns(generation, scope)) return;
      const names: Record<string, string> = {};
      for (const entry of Wire.rows(rawLaunchers, 'launchers')) {
        const key = Wire.text(entry, 'name');
        const title = Wire.text(entry, 'title');
        if (key && title) names[key] = title;
      }
      if (Object.keys(names).length > 0) this.launcherNames = names;
      const parsed = parseUsageProjectDetailResponse(raw);
      if (parsed) {
        this.projectDetail = parsed;
      } else {
        this.detailError = 'failed';
      }
    } catch (_) {
      if (serial !== this.detailSerial || !owner.owns(generation, scope)) return;
      this.detailError = 'failed';
    } finally {
      if (serial === this.detailSerial) {
        this.detailLoading = false;
      }
    }
  }

  private closeProjectDetail(): void {
    this.detailSerial++;
    this.selectedProject = undefined;
    this.projectDetail = undefined;
    this.detailLoading = false;
    this.detailError = '';
  }

  private projectDisplayName(project: UsageProject): string {
    if (project.kind === 'home') return tr('token_usage_project_home');
    if (project.kind === 'temp') return tr('token_usage_project_temp');
    if (project.kind === 'assistant') return tr('token_usage_project_assistant');
    if (project.kind === 'unknown' || !project.name.trim()) return tr('token_usage_project_unknown');
    return project.name;
  }

  private summaryTokens(): UsageTokens {
    if (this.pickedDate && this.daysData) {
      const hit = this.daysData.days.find((day) => day.date === this.pickedDate);
      if (hit) return hit.tokens;
    }
    if (this.daysData && this.daysData.days.length > 0) {
      return sumLastDaysTokens(this.daysData.days, this.fetchedRangeDays);
    }
    return this.hoursData?.total ?? emptyUsageTokens();
  }

  private rangeTitleLabel(): string {
    return this.fetchedRangeDays >= USAGE_DAYS_WIDE ? tr('token_pace_range_1y') : tr('token_pace_range_20w');
  }

  private paceSummary(): UsagePaceSummary | null {
    if (!this.hoursData || this.hoursData.stored === false) return null;
    return evaluateUsagePace(this.hoursData.pace);
  }

  private paceDirectionLabel(pace: UsagePaceSummary): string {
    if (pace.direction === 'ahead' && pace.deltaPercent !== null) {
      return tr('token_pace_ahead').replace('{percent}', String(Math.abs(pace.deltaPercent)));
    }
    if (pace.direction === 'lighter' && pace.deltaPercent !== null) {
      return tr('token_pace_lighter').replace('{percent}', String(Math.abs(pace.deltaPercent)));
    }
    return tr('token_pace_on_pace');
  }

  private paceDirectionTone(pace: UsagePaceSummary): 'working' | 'unread' | 'neutral' {
    if (pace.direction === 'ahead') return 'working';
    if (pace.direction === 'lighter') return 'unread';
    return 'neutral';
  }

  private projectSplit(): ProjectGroupSplitSummary | null {
    return summarizeProjectGroupSplit(this.projectsData, this.projectRange);
  }

  private heatCellColor(level: number): ResourceColor {
    if (level <= 0) return Colors.control;
    return Colors.link;
  }

  private heatCellOpacity(level: number): number {
    if (level <= 0) return 1;
    if (level === 1) return 0.22;
    if (level === 2) return 0.45;
    if (level === 3) return 0.7;
    return 1.0;
  }

  private rangeLabel(range: UsageProjectRangeKey): string {
    if (range === 'today') return tr('token_usage_range_today');
    if (range === '3d') return tr('token_usage_range_3d');
    return tr('token_usage_range_7d');
  }

  @Builder summaryStat(label: string, value: string, highlight: boolean = false) {
    Column({ space: Tokens.spaceXxs }) {
      Text(label)
        .fontSize(Tokens.typeSize('label', this.isCompact))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
      Text(value)
        .fontSize(Tokens.typeSize('metricCompact', this.isCompact))
        .minFontScale(Tokens.typeMinScale('metricCompact'))
        .maxFontScale(Tokens.typeMaxScale('metricCompact'))
        .fontWeight(FontWeight.Bold)
        .fontColor(highlight ? Colors.positive : Colors.ink)
        .fontFeature(Tokens.tabularNumerals)
        .maxLines(1)
    }
    .constraintSize({ minWidth: 74 })
    .margin({ right: Tokens.spaceM, top: Tokens.spaceXs })
    .alignItems(HorizontalAlign.Start)
  }

  @Builder totalsSummaryCard() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceS }) {
        Column({ space: Tokens.spaceXxs }) {
          Text(this.pickedDate ? this.pickedDate : this.rangeTitleLabel())
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
            .maxLines(1)
          Text(TokenFormat.count(this.summaryTokens().total))
            .fontSize(Tokens.typeSize('metricHero', this.isCompact))
            .minFontScale(Tokens.typeMinScale('metricHero'))
            .maxFontScale(Tokens.typeMaxScale('metricHero'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .fontFeature(Tokens.tabularNumerals)
            .maxLines(1)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        PersonaStatusPill({
          tone: cacheHitRatePercent(this.summaryTokens()) >= 75 ? 'unread' : 'neutral',
          label: tr('token_usage_hit_rate') + ' ' + String(cacheHitRatePercent(this.summaryTokens())) + '%',
          identity: 'token.usage.hit_rate'
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Divider().strokeWidth(Tokens.divider).color(Colors.divider)

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        this.summaryStat(tr('token_usage_input'), TokenFormat.count(this.summaryTokens().input))
        this.summaryStat(tr('token_usage_output'), TokenFormat.count(this.summaryTokens().output))
        this.summaryStat(tr('token_usage_cache_read'), TokenFormat.count(this.summaryTokens().cacheRead), true)
      }
      .width('100%')

      if (!this.pickedDate && this.daysData && this.daysData.days.length > 0) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('token_usage_range_today') + ' ' + TokenFormat.count(sumLastDaysTokens(this.daysData.days, 1).total))
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
          Text('·').fontSize(Tokens.typeSize('label', this.isCompact)).minFontScale(Tokens.typeMinScale('label')).maxFontScale(Tokens.typeMaxScale('label')).fontColor(Colors.tertiary)
          Text(tr('token_usage_range_7d') + ' ' + TokenFormat.count(sumLastDaysTokens(this.daysData.days, 7).total))
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
        }
        .width('100%')
      } else if (this.pickedDate) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('token_usage_cache_write') + ' ' + TokenFormat.count(this.summaryTokens().cacheWrite))
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
            .layoutWeight(1)
          Button(tr('clear'), { type: ButtonType.Normal })
            .buttonStyle(ButtonStyleMode.TEXTUAL)
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.link)
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
            .onClick(() => {
              Haptics.tap();
              this.pickedDate = '';
            })
            .id('token.usage.clear_day')
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('token.usage.summary')
  }

  @Builder heatmapCard() {
    Column({ space: Tokens.spaceXs }) {
      PersonaSectionLabel({
        text: tr('token_usage_heatmap_title'),
        trailing: this.pickedDate ? this.pickedDate : tr('token_usage_heatmap_tap_hint')
      })

      Column({ space: Tokens.spaceSm }) {
        if (this.heatmap.months.length > 0) {
          Row({ space: Tokens.spaceXxs }) {
            ForEach(this.heatmap.months, (m: HeatmapMonthLabel) => {
              Text(m.label)
                .fontSize(Tokens.typeSize('label', this.isCompact))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
                .layoutWeight(1)
                .maxLines(1)
            }, (m: HeatmapMonthLabel) => String(m.column) + ':' + m.label)
          }
          .width('100%')
        }

        Row({ space: 3 }) {
          ForEach(this.heatmap.columns, (col: HeatmapCell[], colIdx: number) => {
            Column({ space: 3 }) {
              ForEach(col, (cell: HeatmapCell, rowIdx: number) => {
                if (cell.level < 0 || !cell.date) {
                  Blank().width('100%').aspectRatio(1)
                } else {
                  Button({ type: ButtonType.Normal }) {
                    Row().width('100%').height('100%')
                  }
                  .width('100%')
                  .aspectRatio(1)
                  .padding(0)
                  .backgroundColor(this.heatCellColor(cell.level))
                  .opacity(this.heatCellOpacity(cell.level))
                  .borderRadius(4)
                  .border({
                    width: this.pickedDate === cell.date ? 2 : cell.isToday ? 1 : 0,
                    color: this.pickedDate === cell.date || cell.isToday ? Colors.ink : Color.Transparent,
                    radius: 4
                  })
                  .accessibilityText(cell.date + ' · ' + TokenFormat.count(cell.tokens.total))
                  .onClick(() => {
                    Haptics.tap();
                    this.pickedDate = this.pickedDate === cell.date ? '' : (cell.date || '');
                  })
                  .id('token.usage.cell.' + cell.date)
                }
              }, (cell: HeatmapCell, rowIdx: number) =>
                String(colIdx) + ':' + String(rowIdx) + ':' + (cell.date || 'future') + ':' + String(cell.level)
              )
            }
            .layoutWeight(1)
          }, (col: HeatmapCell[], colIdx: number) =>
            String(colIdx) + ':' + (col[0]?.date || '') + ':' + col.map((c: HeatmapCell) => String(c.level)).join('')
          )
        }
        .width('100%')
        .id('token.usage.heatmap.grid')

        Row({ space: Tokens.spaceXs }) {
          Blank().layoutWeight(1)
          Text(tr('token_usage_less'))
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
          ForEach([0, 1, 2, 3, 4], (level: number) => {
            Rect()
              .width(9)
              .height(9)
              .radius(2)
              .fill(this.heatCellColor(level))
              .opacity(this.heatCellOpacity(level))
          }, (level: number) => String(level))
          Text(tr('token_usage_more'))
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }

  @Builder rangeSegmentPicker() {
    Row({ space: Tokens.spaceXxs }) {
      ForEach(['today', '3d', '7d'], (key: UsageProjectRangeKey) => {
        Button({ type: ButtonType.Normal }) {
          Text(this.rangeLabel(key))
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(this.projectRange === key ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(this.projectRange === key ? Colors.ink : Colors.secondary)
            .maxLines(1)
        }
        .layoutWeight(1)
        .constraintSize({ minHeight: 32 })
        .responseRegion({ x: 0, y: -6, width: '100%', height: Tokens.controlBar })
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
        .backgroundColor(this.projectRange === key ? Colors.sheetCard : Color.Transparent)
        .borderRadius(Tokens.radiusControl - 1)
        .shadow(this.projectRange === key ? PhoneStyle.cardElevation(this.env.dark) : { radius: 0, color: Color.Transparent })
        .accessibilitySelected(this.projectRange === key)
        .accessibilityText(this.rangeLabel(key))
        .onClick(() => {
          Haptics.selection();
          Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
            this.projectRange = key;
          });
        })
        .id('token.usage.range.' + key)
      }, (key: UsageProjectRangeKey) => key)
    }
    .width('100%')
    .padding(3)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusControl)
  }

  @Builder progressMeter(fraction: number, fillColor: ResourceColor = Colors.link) {
    Stack({ alignContent: Alignment.Start }) {
      Row().width('100%').height(6).borderRadius(3).backgroundColor(Colors.control)
      Row()
        .width(String(Math.round(Math.max(0, Math.min(1, fraction)) * 100)) + '%')
        .height(6)
        .borderRadius(3)
        .backgroundColor(fillColor)
    }
    .width('100%')
    .height(6)
    .clip(true)
  }

  @Builder paceComparisonCard() {
    if (this.paceSummary()) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: tr('token_pace_section_title') })
        Column({ space: Tokens.spaceM }) {
          Row({ space: Tokens.spaceS }) {
            Column({ space: 2 }) {
              Text(tr('token_usage_range_today'))
                .fontSize(Tokens.typeSize('label', this.isCompact))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
              Text(TokenFormat.count(this.paceSummary()!.today))
                .fontSize(Tokens.typeSize('metricCompact', this.isCompact))
                .minFontScale(Tokens.typeMinScale('metricCompact'))
                .maxFontScale(Tokens.typeMaxScale('metricCompact'))
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .fontFeature(Tokens.tabularNumerals)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            PersonaStatusPill({
              tone: this.paceDirectionTone(this.paceSummary()!),
              label: this.paceDirectionLabel(this.paceSummary()!),
              identity: 'token.usage.pace.badge'
            })
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          Row({ space: Tokens.spaceS }) {
            this.summaryStat(tr('token_pace_usual_by_now'), TokenFormat.count(this.paceSummary()!.usualByNow))
            this.summaryStat(tr('token_pace_projected'), TokenFormat.count(this.paceSummary()!.projected), true)
            this.summaryStat(
              tr('token_pace_usual_day').replace('{days}', String(Math.max(1, this.paceSummary()!.days))),
              TokenFormat.count(this.paceSummary()!.usualDay)
            )
          }
          .width('100%')

          this.progressMeter(this.paceSummary()!.todayProgressFraction, Colors.link)
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .id('token.usage.pace')
    }
  }

  @Builder projectRowItem(item: RankedUsageProject, barColor: ResourceColor) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: Tokens.spaceXs }) {
        Row({ space: Tokens.spaceS }) {
          Text(this.projectDisplayName(item.project))
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Text(TokenFormat.count(item.project.tokens.total) + ' · ' + formatSharePercent(item.sharePercent))
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
            .maxLines(1)
          SymbolGlyph(Symbols.expand)
            .fontSize('12vp')
            .fontColor([Colors.tertiary])
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        this.progressMeter(item.progressFraction, barColor)
      }
      .width('100%')
    }
    .width('100%')
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(Color.Transparent)
    .accessibilityText(
      this.projectDisplayName(item.project) + ' · ' + TokenFormat.count(item.project.tokens.total) +
        ' · ' + formatSharePercent(item.sharePercent)
    )
    .onClick(() => {
      this.openProject(item.project).catch(() => undefined);
    })
    .id('token.usage.project.' + item.project.key)
  }

  private modelSlotColor(slot: number): ResourceColor {
    if (slot === 1) return Colors.link;
    if (slot === 2) return Colors.teal;
    if (slot === 3) return Colors.ai;
    if (slot === 4) return Colors.working;
    if (slot === 5) return Colors.positive;
    return Colors.tertiary;
  }

  private showModelSplit(): boolean {
    return hasUsageModels(this.projectsData);
  }

  private modelsSplit(): UsageModelsSplitSummary | null {
    return summarizeUsageModels(this.projectsData, this.projectRange);
  }

  private modelChart(): UsageModelChartData {
    return buildModelStackedColumns(this.projectsData, this.projectRange);
  }

  @Builder splitAxisPicker() {
    Row({ space: Tokens.spaceXxs }) {
      Button({ type: ButtonType.Normal }) {
        Text(tr('token_usage_switch_project'))
          .fontSize(Tokens.typeSize('caption', this.isCompact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(this.splitAxis === 'project' ? FontWeight.Bold : FontWeight.Medium)
          .fontColor(this.splitAxis === 'project' ? Colors.ink : Colors.secondary)
          .maxLines(1)
      }
      .layoutWeight(1)
      .constraintSize({ minHeight: 32 })
      .responseRegion({ x: 0, y: -6, width: '100%', height: Tokens.controlBar })
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
      .backgroundColor(this.splitAxis === 'project' ? Colors.sheetCard : Color.Transparent)
      .borderRadius(Tokens.radiusControl - 1)
      .shadow(this.splitAxis === 'project' ? PhoneStyle.cardElevation(this.env.dark) : { radius: 0, color: Color.Transparent })
      .accessibilitySelected(this.splitAxis === 'project')
      .accessibilityText(tr('token_usage_switch_project'))
      .onClick(() => {
        Haptics.selection();
        this.splitAxis = 'project';
      })
      .id('token.usage.split.project')

      Button({ type: ButtonType.Normal }) {
        Text(tr('token_usage_switch_model'))
          .fontSize(Tokens.typeSize('caption', this.isCompact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(this.splitAxis === 'model' ? FontWeight.Bold : FontWeight.Medium)
          .fontColor(this.splitAxis === 'model' ? Colors.ink : Colors.secondary)
          .maxLines(1)
      }
      .layoutWeight(1)
      .constraintSize({ minHeight: 32 })
      .responseRegion({ x: 0, y: -6, width: '100%', height: Tokens.controlBar })
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
      .backgroundColor(this.splitAxis === 'model' ? Colors.sheetCard : Color.Transparent)
      .borderRadius(Tokens.radiusControl - 1)
      .shadow(this.splitAxis === 'model' ? PhoneStyle.cardElevation(this.env.dark) : { radius: 0, color: Color.Transparent })
      .accessibilitySelected(this.splitAxis === 'model')
      .accessibilityText(tr('token_usage_switch_model'))
      .onClick(() => {
        Haptics.selection();
        this.splitAxis = 'model';
      })
      .id('token.usage.split.model')
    }
    .width('100%')
    .padding(3)
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusControl)
  }

  @Builder modelRowItem(item: UsageModelRowItem, barColor: ResourceColor, muted: boolean = false) {
    Column({ space: Tokens.spaceXs }) {
      Button({ type: ButtonType.Normal }) {
        Column({ space: Tokens.spaceXs }) {
          Row({ space: Tokens.spaceS }) {
            Circle().width(8).height(8).fill(barColor)
            Text(item.displayName || tr('token_usage_unknown_model'))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(muted ? Colors.secondary : Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .layoutWeight(1)
            Text(TokenFormat.count(item.model.tokens.total) + ' · ' + formatSharePercent(item.sharePercent))
              .fontSize(Tokens.typeSize('caption', this.isCompact))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .fontFeature(Tokens.tabularNumerals)
              .maxLines(1)
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          this.progressMeter(item.progressFraction, barColor)
        }
        .width('100%')
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlBar })
      .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .backgroundColor(Color.Transparent)
      .accessibilityText(
        (item.displayName || tr('token_usage_unknown_model')) + ' · ' +
          TokenFormat.count(item.model.tokens.total) + ' · ' + formatSharePercent(item.sharePercent)
      )
      .onClick(() => {
        Haptics.selection();
        const key = item.model.key || '__unknown__';
        this.selectedModelKey = this.selectedModelKey === key ? '' : key;
      })
      .id('token.usage.model.' + (item.model.key || 'unknown'))

      if (this.selectedModelKey === (item.model.key || '__unknown__')) {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          this.summaryStat(tr('token_usage_input'), TokenFormat.count(item.model.tokens.input))
          this.summaryStat(tr('token_usage_output'), TokenFormat.count(item.model.tokens.output))
          this.summaryStat(tr('token_usage_cache_read'), TokenFormat.count(item.model.tokens.cacheRead), true)
          this.summaryStat(tr('token_usage_cache_write'), TokenFormat.count(item.model.tokens.cacheWrite))
          this.summaryStat(tr('token_usage_requests'), String(item.model.tokens.requests))
          this.summaryStat(tr('token_usage_hit_rate'), String(Math.round(cacheHitRatePercent(item.model.tokens))) + '%')
        }
        .width('100%')
        .padding(Tokens.spaceS)
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)
      }
    }
    .width('100%')
  }

  @Builder modelStackedChartCard(chart: UsageModelChartData) {
    if (chart.columns.length > 0 && chart.maxTotal > 0) {
      Column({ space: Tokens.spaceS }) {
        Text(tr('token_usage_model_daily_chart'))
          .fontSize(Tokens.typeSize('label', this.isCompact))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)

        Row({ space: 3 }) {
          ForEach(chart.columns, (col: UsageModelStackedColumn) => {
            Column() {
              Blank().layoutWeight(1)
              Column({ space: 1 }) {
                ForEach(col.segments.slice().reverse(), (seg: UsageModelStackedSegment) => {
                  Row()
                    .width('100%')
                    .height(Math.max(2, Math.round(seg.fractionOfMax * 58)))
                    .backgroundColor(this.modelSlotColor(seg.slot))
                    .borderRadius(2)
                }, (seg: UsageModelStackedSegment) => String(seg.slot) + ':' + String(seg.tokens))
              }
              .width('100%')
              .alignItems(HorizontalAlign.Center)
            }
            .layoutWeight(1)
            .height(64)
            .alignItems(HorizontalAlign.Center)
          }, (col: UsageModelStackedColumn) => col.key + ':' + String(col.total))
        }
        .width('100%')
        .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl)

        if (chart.slots.length > 0) {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
            ForEach(chart.slots, (slotMeta: UsageModelSlotMeta) => {
              Row({ space: 4 }) {
                Circle().width(7).height(7).fill(this.modelSlotColor(slotMeta.slot))
                Text(slotMeta.displayName)
                  .fontSize(Tokens.typeSize('label', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .maxLines(1)
              }
              .margin({ right: Tokens.spaceM, top: Tokens.spaceXxs })
            }, (slotMeta: UsageModelSlotMeta) => String(slotMeta.slot) + ':' + slotMeta.modelKey)
          }
          .width('100%')
        }
      }
      .width('100%')
      .id('token.usage.models.chart')
    }
  }

  @Builder modelsBreakdownContent() {
    if (this.modelsSplit()) {
      if (
        this.modelsSplit()!.slotted.length === 0 &&
        this.modelsSplit()!.otherModels.length === 0 &&
        !this.modelsSplit()!.unknownModel
      ) {
        Text(tr('token_usage_no_models'))
          .fontSize(Tokens.typeSize('secondary', this.isCompact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
          .width('100%')
          .textAlign(TextAlign.Center)
      } else {
        Column({ space: Tokens.spaceS }) {
          this.modelStackedChartCard(this.modelChart())

          ForEach(this.modelsSplit()!.slotted, (item: UsageModelRowItem) => {
            this.modelRowItem(item, this.modelSlotColor(item.model.slot))
          }, (item: UsageModelRowItem) => 'slot:' + String(item.model.slot) + ':' + item.model.key + ':' + String(item.model.tokens.total))

          if (this.modelsSplit()!.otherModels.length > 0) {
            Column({ space: Tokens.spaceXs }) {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceS }) {
                  Circle().width(8).height(8).fill(Colors.tertiary)
                  Text(tr('token_usage_other_models').replace('{count}', String(this.modelsSplit()!.otherModels.length)))
                    .fontSize(Tokens.typeSize('secondary', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.secondary)
                    .layoutWeight(1)
                    .maxLines(1)
                  Text(TokenFormat.count(this.modelsSplit()!.otherTokens.total) + ' · ' + formatSharePercent(this.modelsSplit()!.otherSharePercent))
                    .fontSize(Tokens.typeSize('caption', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .fontFeature(Tokens.tabularNumerals)
                  SymbolGlyph(this.otherModelsExpanded ? Symbols.down : Symbols.expand)
                    .fontSize('12vp')
                    .fontColor([Colors.tertiary])
                }
                .width('100%')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .backgroundColor(Color.Transparent)
              .accessibilityText(tr('token_usage_other_models').replace('{count}', String(this.modelsSplit()!.otherModels.length)))
              .onClick(() => {
                Haptics.selection();
                this.otherModelsExpanded = !this.otherModelsExpanded;
              })
              .id('token.usage.models.other')

              if (this.otherModelsExpanded) {
                Column({ space: Tokens.spaceXs }) {
                  ForEach(this.modelsSplit()!.otherModels, (sub: UsageModelRowItem) => {
                    this.modelRowItem(sub, Colors.tertiary, true)
                  }, (sub: UsageModelRowItem) => 'other-m:' + sub.model.key + ':' + String(sub.model.tokens.total))
                }
                .width('100%')
                .padding({ left: Tokens.spaceM })
              }
            }
            .width('100%')
          }

          if (this.modelsSplit()!.unknownModel) {
            Column({ space: Tokens.spaceXxs }) {
              this.modelRowItem(this.modelsSplit()!.unknownModel!, Colors.tertiary, true)
              Text(tr('token_usage_unknown_model_note'))
                .fontSize(Tokens.typeSize('label', this.isCompact))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.tertiary)
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
          }
        }
        .width('100%')
      }
    }
  }

  @Builder projectsSection() {
    if (this.projectsData) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({
          text: this.splitAxis === 'model' && this.showModelSplit()
            ? tr('token_usage_switch_model')
            : tr('token_usage_by_project')
        })

        Column({ space: Tokens.spaceM }) {
          if (this.showModelSplit()) {
            this.splitAxisPicker()
          }
          this.rangeSegmentPicker()

          if (this.splitAxis === 'model' && this.showModelSplit()) {
            this.modelsBreakdownContent()
          } else if (!this.projectSplit() || (this.projectSplit()!.developmentProjects.length === 0 &&
            this.projectSplit()!.otherProjects.length === 0 &&
            this.projectSplit()!.unknownProjects.length === 0 &&
            !this.projectSplit()!.hasNotSplit)) {
            Text(tr('token_usage_no_projects'))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
              .width('100%')
              .textAlign(TextAlign.Center)
          } else {
            Column({ space: Tokens.spaceM }) {
              // Dev vs Non-Dev proportional bar
              Column({ space: Tokens.spaceXs }) {
                Row({ space: 2 }) {
                  if (this.projectSplit()!.developmentShare > 0) {
                    Blank()
                      .height(7)
                      .layoutWeight(Math.max(1, Math.round(this.projectSplit()!.developmentShare * 100)))
                      .backgroundColor(Colors.link)
                      .borderRadius(3)
                  }
                  if (this.projectSplit()!.otherShare > 0) {
                    Blank()
                      .height(7)
                      .layoutWeight(Math.max(1, Math.round(this.projectSplit()!.otherShare * 100)))
                      .backgroundColor(Colors.teal)
                      .borderRadius(3)
                  }
                  if (this.projectSplit()!.unknownAndNotSplitShare > 0) {
                    Blank()
                      .height(7)
                      .layoutWeight(Math.max(1, Math.round(this.projectSplit()!.unknownAndNotSplitShare * 100)))
                      .backgroundColor(Colors.tertiary)
                      .borderRadius(3)
                  }
                }
                .width('100%')
                .height(7)
                .backgroundColor(Colors.control)
                .borderRadius(4)
                .clip(true)
                .id('token.usage.projects.split_bar')

                Row({ space: Tokens.spaceM }) {
                  Row({ space: 4 }) {
                    Circle().width(7).height(7).fill(Colors.link)
                    Text(tr('token_pace_group_development') + ' ' + formatSharePercent(this.projectSplit()!.developmentShare * 100))
                      .fontSize(Tokens.typeSize('label', this.isCompact))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontColor(Colors.secondary)
                      .fontFeature(Tokens.tabularNumerals)
                  }
                  Row({ space: 4 }) {
                    Circle().width(7).height(7).fill(Colors.teal)
                    Text(tr('token_pace_group_other') + ' ' + formatSharePercent(this.projectSplit()!.otherShare * 100))
                      .fontSize(Tokens.typeSize('label', this.isCompact))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontColor(Colors.secondary)
                      .fontFeature(Tokens.tabularNumerals)
                  }
                  Blank().layoutWeight(1)
                }
                .width('100%')
              }
              .width('100%')

              if (this.projectSplit()!.developmentProjects.length > 0) {
                Row({ space: Tokens.spaceS }) {
                  Circle().width(7).height(7).fill(Colors.link)
                  Text(tr('token_pace_group_development'))
                    .fontSize(Tokens.typeSize('sectionHeader', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('sectionHeader'))
                    .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                    .fontWeight(FontWeight.Bold)
                    .fontColor(Colors.secondary)
                    .layoutWeight(1)
                  Text(TokenFormat.count(this.projectSplit()!.developmentTokens) + ' · ' + formatSharePercent(this.projectSplit()!.developmentShare * 100))
                    .fontSize(Tokens.typeSize('label', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .fontFeature(Tokens.tabularNumerals)
                }
                .width('100%')
                ForEach(this.projectSplit()!.developmentProjects, (item: RankedUsageProject) => {
                  this.projectRowItem(item, Colors.link)
                }, (item: RankedUsageProject) => 'dev:' + item.project.key + ':' + String(item.project.tokens.total))
              }

              if (this.projectSplit()!.otherProjects.length > 0) {
                Row({ space: Tokens.spaceS }) {
                  Circle().width(7).height(7).fill(Colors.teal)
                  Text(tr('token_pace_group_other'))
                    .fontSize(Tokens.typeSize('sectionHeader', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('sectionHeader'))
                    .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                    .fontWeight(FontWeight.Bold)
                    .fontColor(Colors.secondary)
                    .layoutWeight(1)
                  Text(TokenFormat.count(this.projectSplit()!.otherTokens) + ' · ' + formatSharePercent(this.projectSplit()!.otherShare * 100))
                    .fontSize(Tokens.typeSize('label', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .fontFeature(Tokens.tabularNumerals)
                }
                .width('100%')
                ForEach(this.projectSplit()!.otherProjects, (item: RankedUsageProject) => {
                  this.projectRowItem(item, Colors.teal)
                }, (item: RankedUsageProject) => 'other:' + item.project.key + ':' + String(item.project.tokens.total))
              }

              if (this.projectSplit()!.unknownProjects.length > 0) {
                ForEach(this.projectSplit()!.unknownProjects, (item: RankedUsageProject) => {
                  this.projectRowItem(item, Colors.tertiary)
                }, (item: RankedUsageProject) => 'unk:' + item.project.key + ':' + String(item.project.tokens.total))
              }

              if (this.projectSplit()!.hasNotSplit) {
                Column({ space: Tokens.spaceXs }) {
                  Row({ space: Tokens.spaceS }) {
                    Text(tr('token_pace_not_split_label'))
                      .fontSize(Tokens.typeSize('secondary', this.isCompact))
                      .minFontScale(Tokens.typeMinScale('secondary'))
                      .maxFontScale(Tokens.typeMaxScale('secondary'))
                      .fontColor(Colors.secondary)
                      .layoutWeight(1)
                      .maxLines(1)
                    Text(
                      TokenFormat.count(this.projectSplit()!.notSplitTokens) + ' · ' +
                        formatSharePercent((this.projectSplit()!.notSplitTokens / Math.max(1, this.projectSplit()!.totalTokens)) * 100)
                    )
                      .fontSize(Tokens.typeSize('caption', this.isCompact))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontColor(Colors.secondary)
                      .fontFeature(Tokens.tabularNumerals)
                  }
                  .width('100%')
                  this.progressMeter(
                    this.projectSplit()!.notSplitTokens / Math.max(1, this.projectSplit()!.totalTokens),
                    Colors.tertiary
                  )
                }
                .width('100%')
                .id('token.usage.projects.not_split')
              }
            }
            .width('100%')
          }
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder breakdownPartsCard(title: string, parts: RankedUsagePart[], fallbackName: string) {
    if (parts.length > 0) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: title })
        Column({ space: Tokens.spaceM }) {
          ForEach(parts, (entry: RankedUsagePart) => {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                Text(entry.part.name || entry.part.key || fallbackName)
                  .fontSize(Tokens.typeSize('secondary', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                  .maxLines(1)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })
                  .layoutWeight(1)
                Text(TokenFormat.count(entry.part.tokens.total) + ' · ' + formatSharePercent(entry.sharePercent))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .fontFeature(Tokens.tabularNumerals)
                  .maxLines(1)
              }
              .width('100%')
              this.progressMeter(entry.progressFraction)
            }
            .width('100%')
          }, (entry: RankedUsagePart) => entry.part.key + ':' + String(entry.part.tokens.total))
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
  }

  @Builder projectDetailContent(project: UsageProject) {
    Column({ space: Tokens.spaceL }) {
      this.rangeSegmentPicker()

      if (this.detailLoading && !this.projectDetail) {
        Row() { LoadingProgress().width(Tokens.controlCompact).height(Tokens.controlCompact) }
          .width('100%')
          .justifyContent(FlexAlign.Center)
          .padding(Tokens.spaceXl)
      } else if (this.detailError && !this.projectDetail) {
        Text(tr(this.detailError))
          .fontSize(Tokens.typeSize('secondary', this.isCompact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding(Tokens.spaceL)
          .width('100%')
          .textAlign(TextAlign.Center)
      } else if (this.projectDetail) {
        this.projectDetailBreakdown(this.projectDetail)
      }
    }
    .width('100%')
    .padding(
      this.embedded
        ? { top: Tokens.spaceM, bottom: Tokens.spaceXl }
        : { left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl }
    )
    .alignItems(HorizontalAlign.Start)
    .id('token.usage.project.detail')
  }

  @Builder projectDetailBody(project: UsageProject) {
    if (this.embedded) {
      Column() {
        this.projectDetailContent(project)
      }
      .width('100%')
    } else {
      Scroll() {
        this.projectDetailContent(project)
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.TopStart)
    }
  }

  private selectedBarFrom(summary: HourlyActivitySummary, pickedId: string): ActivityBarItem | undefined {
    const id = pickedId || summary.peakId;
    return summary.bars.find((b: ActivityBarItem) => b.id === id) || summary.bars[summary.bars.length - 1];
  }

  private formattedAgentParts(parts: RankedUsagePart[]): RankedUsagePart[] {
    const notSplit = tr('token_usage_not_split');
    return parts.map((entry: RankedUsagePart): RankedUsagePart => ({
      part: {
        key: entry.part.key,
        name: formatAgentDisplayName(entry.part.key || entry.part.name, notSplit),
        tokens: entry.part.tokens
      },
      progressFraction: entry.progressFraction,
      sharePercent: entry.sharePercent
    }));
  }

  private formattedLauncherParts(parts: RankedUsagePart[]): RankedUsagePart[] {
    const terminal = tr('token_usage_launcher_terminal');
    return parts.map((entry: RankedUsagePart): RankedUsagePart => ({
      part: {
        key: entry.part.key,
        name: formatLauncherDisplayName(entry.part.key, terminal, this.launcherNames),
        tokens: entry.part.tokens
      },
      progressFraction: entry.progressFraction,
      sharePercent: entry.sharePercent
    }));
  }

  @Builder activityStripCard(title: string, summary: HourlyActivitySummary, pickedId: string, onPick: (id: string) => void, identity: string) {
    if (summary.bars.length > 0) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({
          text: title,
          trailing: this.selectedBarFrom(summary, pickedId)
            ? this.selectedBarFrom(summary, pickedId)!.label + ' · ' + TokenFormat.count(this.selectedBarFrom(summary, pickedId)!.tokens.total)
            : ''
        })
        Column({ space: Tokens.spaceS }) {
          Row({ space: 3 }) {
            ForEach(summary.bars, (bar: ActivityBarItem) => {
              Button({ type: ButtonType.Normal }) {
                Column() {
                  Blank().layoutWeight(1)
                  Row()
                    .width('100%')
                    .height(Math.max(4, Math.round(bar.fraction * 68)))
                    .borderRadius(2)
                    .backgroundColor((pickedId || summary.peakId) === bar.id ? Colors.link : Colors.accentWell)
                }
                .width('100%')
                .height(72)
                .justifyContent(FlexAlign.End)
              }
              .layoutWeight(1)
              .height(72)
              .padding(0)
              .backgroundColor(Color.Transparent)
              .accessibilityText(bar.label + ' · ' + TokenFormat.count(bar.tokens.total))
              .onClick(() => {
                Haptics.tap();
                onPick(bar.id);
              })
              .id(identity + '.bar.' + bar.id)
            }, (bar: ActivityBarItem) => bar.id + ':' + String(bar.tokens.total) + ':' + ((pickedId || summary.peakId) === bar.id ? '1' : '0'))
          }
          .width('100%')
          .alignItems(VerticalAlign.Bottom)

          Row() {
            Text(summary.bars[0].shortLabel)
              .fontSize(Tokens.typeSize('label', this.isCompact))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
            Blank().layoutWeight(1)
            if (summary.bars.length > 2) {
              Text(summary.bars[Math.floor(summary.bars.length / 2)].shortLabel)
                .fontSize(Tokens.typeSize('label', this.isCompact))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
              Blank().layoutWeight(1)
            }
            Text(summary.bars[summary.bars.length - 1].shortLabel)
              .fontSize(Tokens.typeSize('label', this.isCompact))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
          }
          .width('100%')
        }
        .width('100%')
        .padding(Tokens.spaceM)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .id(identity)
    }
  }

  @Builder hoursSection() {
    if (this.hoursData) {
      Column({ space: Tokens.spaceM }) {
        this.activityStripCard(
          tr('token_usage_recent_hourly'),
          buildRecentHourlyActivity(this.hoursData.hours, 24),
          this.pickedHourId,
          (id: string) => { this.pickedHourId = id; },
          'token.usage.hours'
        )
        this.breakdownPartsCard(
          tr('token_usage_by_machine_7d'),
          rankMachineShares(this.hoursData.machines),
          tr('token_usage_removed_computer')
        )
        this.breakdownPartsCard(
          tr('token_usage_by_agent_7d'),
          this.formattedAgentParts(rankAgentShares(this.hoursData.agents)),
          tr('token_usage_not_split')
        )
      }
      .width('100%')
    }
  }

  @Builder placesCard(places: RankedUsagePlace[]) {
    if (places.length > 0) {
      Column({ space: Tokens.spaceS }) {
        PersonaSectionLabel({ text: tr('token_usage_by_place') })
        Column({ space: Tokens.spaceM }) {
          ForEach(places, (entry: RankedUsagePlace) => {
            Column({ space: Tokens.spaceXs }) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph(entry.place.worktree ? $r('sys.symbol.arrow_triangle_divide') : Symbols.folder)
                  .fontSize('14vp')
                  .fontColor([Colors.link])
                Column({ space: Tokens.spaceXxs }) {
                  Text(entry.place.place)
                    .fontSize(Tokens.typeSize('secondary', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.ink)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  Text((entry.place.machineName || tr('token_usage_removed_computer')) +
                    (entry.place.worktree ? ' · ' + tr('token_usage_worktree') : ''))
                    .fontSize(Tokens.typeSize('label', this.isCompact))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .maxLines(1)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                Text(TokenFormat.count(entry.place.tokens.total) + ' · ' + formatSharePercent(entry.sharePercent))
                  .fontSize(Tokens.typeSize('caption', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .fontFeature(Tokens.tabularNumerals)
                  .maxLines(1)
              }
              .width('100%')
              .alignItems(VerticalAlign.Top)

              this.progressMeter(entry.progressFraction)
            }
            .width('100%')
          }, (entry: RankedUsagePlace) => entry.place.machine + ':' + entry.place.place + ':' + String(entry.place.tokens.total))
        }
        .width('100%')
        .padding(Tokens.spaceL)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(PhoneStyle.cardRadius)
        .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .id('token.usage.project.places')
    }
  }

  @Builder projectDetailBreakdown(detail: UsageProjectDetailResponse) {
    if (selectProjectBreakdown(detail, this.projectRange)) {
      Column({ space: Tokens.spaceL }) {
        this.projectDetailSummaryCard(selectProjectBreakdown(detail, this.projectRange)!)
        this.activityStripCard(
          tr(this.projectRange === 'today' ? 'token_usage_project_by_hour' : 'token_usage_project_each_day'),
          buildProjectActivityBars(detail, this.projectRange),
          this.pickedProjectBarId,
          (id: string) => { this.pickedProjectBarId = id; },
          'token.usage.project.activity'
        )
        this.placesCard(rankUsagePlaces(selectProjectBreakdown(detail, this.projectRange)!.places))
        this.breakdownPartsCard(
          tr('token_usage_by_machine'),
          rankUsageParts(selectProjectBreakdown(detail, this.projectRange)!.machines),
          tr('token_usage_removed_computer')
        )
        this.breakdownPartsCard(
          tr('token_usage_by_agent'),
          this.formattedAgentParts(rankUsageParts(selectProjectBreakdown(detail, this.projectRange)!.agents)),
          tr('token_usage_not_split')
        )
        this.breakdownPartsCard(
          tr('token_usage_by_model'),
          rankUsageParts(selectProjectBreakdown(detail, this.projectRange)!.models),
          tr('model')
        )
        this.breakdownPartsCard(
          tr('token_usage_by_launcher'),
          this.formattedLauncherParts(rankUsageParts(selectProjectBreakdown(detail, this.projectRange)!.launchers)),
          tr('token_usage_launcher_terminal')
        )
      }
      .width('100%')
    }
  }

  @Builder projectDetailSummaryCard(b: UsageProjectBreakdown) {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceS }) {
        Text(TokenFormat.count(b.total.total))
          .fontSize(Tokens.typeSize('metricHero', this.isCompact))
          .minFontScale(Tokens.typeMinScale('metricHero'))
          .maxFontScale(Tokens.typeMaxScale('metricHero'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .fontFeature(Tokens.tabularNumerals)
          .layoutWeight(1)
        PersonaStatusPill({
          tone: b.cacheHit >= 0.75 ? 'unread' : 'neutral',
          label: tr('token_usage_hit_rate') + ' ' + String(Math.round(b.cacheHit * 100)) + '%'
        })
      }
      .width('100%')

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        this.summaryStat(tr('token_usage_share'), formatSharePercent(b.share * 100))
        this.summaryStat(tr('token_usage_requests'), String(b.total.requests))
        this.summaryStat(tr('token_usage_input'), TokenFormat.count(b.total.input))
        this.summaryStat(tr('token_usage_output'), TokenFormat.count(b.total.output))
      }
      .width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
  }

  build() {
    Column({ space: 0 }) {
      if (this.selectedProject) {
        PersonaSheetHeader({
          title: this.projectDisplayName(this.selectedProject),
          subtitle: this.selectedProject.host || '',
          leadingMark: 'navigationBack',
          closeLabel: tr('back'),
          closeIdentity: 'token.usage.detail.back',
          showDivider: true,
          onClose: () => this.closeProjectDetail()
        })
        this.projectDetailBody(this.selectedProject)
      } else {
        if (!this.embedded) {
          PersonaSheetHeader({
            title: tr('token_usage_title'),
            closeIdentity: 'token.usage.close',
            showDivider: true,
            onClose: () => this.onClose()
          })
        }

        if (this.loading && !this.daysData) {
          Column() {
            LoadingProgress().width(Tokens.controlCompact).height(Tokens.controlCompact)
          }
          .width('100%')
          .constraintSize({ minHeight: this.embedded ? 180 : undefined })
          .layoutWeight(this.embedded ? 0 : 1)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
          .id('token.usage.loading')
        } else if (this.unsupported) {
          Column({ space: Tokens.spaceM }) {
            SymbolGlyph(Symbols.health)
              .fontSize('32vp')
              .fontColor([Colors.secondary])
            Text(tr('token_usage_unsupported'))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .textAlign(TextAlign.Center)
          }
          .width('100%')
          .layoutWeight(this.embedded ? 0 : 1)
          .padding(Tokens.spaceXl)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
          .id('token.usage.unsupported')
        } else if (this.loadError && !this.daysData) {
          Column({ space: Tokens.spaceM }) {
            Text(tr(this.loadError))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .textAlign(TextAlign.Center)
            Button(tr('retry'), { type: ButtonType.Capsule })
              .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .backgroundColor(Colors.action)
              .fontColor(Colors.onAction)
              .accessibilityText(tr('retry'))
              .onClick(() => {
                this.loadAll().catch(() => undefined);
              })
          }
          .width('100%')
          .layoutWeight(this.embedded ? 0 : 1)
          .padding(Tokens.spaceXl)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
        } else if (this.embedded) {
          Column({ space: Tokens.spaceM }) {
            this.totalsSummaryCard()
            this.paceComparisonCard()
            if (this.heatmap.columns.length > 0) {
              this.heatmapCard()
            }
            this.projectsSection()
            this.hoursSection()
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        } else {
          Scroll() {
            Column({ space: Tokens.spaceM }) {
              this.totalsSummaryCard()
              this.paceComparisonCard()
              if (this.heatmap.columns.length > 0) {
                this.heatmapCard()
              }
              this.projectsSection()
              this.hoursSection()
            }
            .width('100%')
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
            .alignItems(HorizontalAlign.Start)
          }
          .width('100%')
          .layoutWeight(1)
          .align(Alignment.TopStart)
        }
      }
    }
    .width('100%')
    .height(this.embedded ? undefined : '100%')
    .backgroundColor(this.embedded ? Color.Transparent : Colors.sheetBackground)
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
    })
    .id(this.embedded ? 'token.usage.embedded' : 'token.usage.sheet')
  }
}
