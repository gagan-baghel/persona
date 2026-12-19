import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import type { ClientModel } from '../models/ClientModel';
import {
  buildTokenHeatmap,
  compactCardHeatmapWeeksForWidth,
  evaluateUsagePace,
  formatSharePercent,
  parseUsageDaysResponse,
  parseUsageHoursResponse,
  parseUsageProjectsResponse,
  sumLastDaysTokens,
  summarizeProjectGroupSplit,
  TokenFormat,
  usageDaysPathForWidth
} from '../core/TokenUsage';
import type {
  HeatmapCell,
  ProjectGroupSplitSummary,
  TokenHeatmapGrid,
  UsageDaysResponse,
  UsageHoursResponse,
  UsagePaceSummary,
  UsageProjectsResponse
} from '../core/TokenUsage';

/**
 * Assistant Home inline Token Calendar Card (`TokenCalendarCard.swift` parity + `#21811` Usual-Day Pace):
 *   - Adaptive days fetch: 140d (20w) on compact phones, 364d (1y) on wide foldable/tablet widths
 *   - Today tokens + 30d total + `#21811` Usual-Day Pace badge (gracefully hidden when server omits pace)
 *   - Compact interactive heatmap + Dev vs Non-Dev proportional bar
 *   - Tap header/footer to expand the full `TokenUsageSheet`
 */
@ComponentV2
export struct TokenCalendarCard {
  @Require @Param model: ClientModel;
  @Param cardWidth: number = 360;
  @Event onExpand: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private daysData: UsageDaysResponse | undefined = undefined;
  @Local private hoursData: UsageHoursResponse | undefined = undefined;
  @Local private projectsData: UsageProjectsResponse | undefined = undefined;
  @Local private heatmap: TokenHeatmapGrid = { weeks: 0, columns: [], months: [], todayCell: null };
  @Local private pickedDate: string = '';
  private loadSerial: number = 0;
  private lastWideBucket: boolean = false;
  private mounted: boolean = false;

  aboutToAppear(): void {
    this.mounted = true;
    this.lastWideBucket = this.cardWidth >= 600;
    void this.loadAll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.loadSerial++;
  }

  private clearUsageState(): void {
    this.daysData = undefined;
    this.hoursData = undefined;
    this.projectsData = undefined;
    this.heatmap = { weeks: 0, columns: [], months: [], todayCell: null };
    this.pickedDate = '';
  }

  @Monitor('model', 'model.connected', 'model.profile')
  onOwnerChanged(): void {
    this.clearUsageState();
    void this.loadAll();
  }

  @Monitor('cardWidth')
  onWidthChanged(): void {
    const isWide = this.cardWidth >= 600;
    if (this.daysData) {
      this.heatmap = buildTokenHeatmap(this.daysData.days, compactCardHeatmapWeeksForWidth(this.cardWidth));
    }
    if (isWide !== this.lastWideBucket) {
      this.lastWideBucket = isWide;
      void this.loadAll();
    }
  }

  private async loadAll(): Promise<void> {
    const owner = this.model;
    const serial = ++this.loadSerial;
    if (!owner.profile.id || (!owner.connected && !owner.demo)) {
      this.clearUsageState();
      return;
    }
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    const isCurrent = (): boolean => this.mounted && serial === this.loadSerial && owner === this.model && owner.owns(generation, scope);
    try {
      const repo = owner.repo();
      const daysPromise = repo.call(usageDaysPathForWidth(this.cardWidth));
      const hoursPromise = repo.call('/api/v1/usage/hours?days=7').catch((): Record<string, Object> => ({}));
      const projectsPromise = repo.call('/api/v1/usage/projects').catch((): Record<string, Object> => ({}));

      const rawDays = await daysPromise;
      if (!isCurrent()) return;
      const parsedDays = parseUsageDaysResponse(rawDays);
      const hasAny = parsedDays.days.some((d) => d.tokens.total > 0);
      if (!parsedDays.stored || !hasAny) {
        this.clearUsageState();
        return;
      }
      this.daysData = parsedDays;
      this.heatmap = buildTokenHeatmap(parsedDays.days, compactCardHeatmapWeeksForWidth(this.cardWidth));

      const rawHours = await hoursPromise;
      if (!isCurrent()) return;
      if (Object.keys(rawHours).length > 0) {
        this.hoursData = parseUsageHoursResponse(rawHours);
      } else {
        this.hoursData = undefined;
      }

      const rawProjects = await projectsPromise;
      if (!isCurrent()) return;
      if (Object.keys(rawProjects).length > 0) {
        const parsedProjects = parseUsageProjectsResponse(rawProjects);
        this.projectsData = parsedProjects.ranges.length > 0 ? parsedProjects : undefined;
      } else {
        this.projectsData = undefined;
      }
    } catch (_) {
      // Clear stale usage and hide card when hub fails or doesn't support token usage history routes.
      if (isCurrent()) {
        this.clearUsageState();
      }
    }
  }

  private paceSummary(): UsagePaceSummary | null {
    if (!this.hoursData || this.hoursData.stored === false) return null;
    return evaluateUsagePace(this.hoursData.pace);
  }

  private groupSplit(): ProjectGroupSplitSummary | null {
    return summarizeProjectGroupSplit(this.projectsData, '7d');
  }

  private paceBadgeLabel(pace: UsagePaceSummary): string {
    if (pace.direction === 'ahead' && pace.deltaPercent !== null) {
      return tr('token_pace_ahead').replace('{percent}', String(Math.abs(pace.deltaPercent)));
    }
    if (pace.direction === 'lighter' && pace.deltaPercent !== null) {
      return tr('token_pace_lighter').replace('{percent}', String(Math.abs(pace.deltaPercent)));
    }
    return tr('token_pace_on_pace');
  }

  private paceBadgeTone(pace: UsagePaceSummary): 'working' | 'unread' | 'neutral' {
    if (pace.direction === 'ahead') return 'working';
    if (pace.direction === 'lighter') return 'unread';
    return 'neutral';
  }

  private heatCellColor(level: number): ResourceColor {
    return level <= 0 ? Colors.control : Colors.link;
  }

  private heatCellOpacity(level: number): number {
    if (level <= 0) return 1;
    if (level === 1) return 0.24;
    if (level === 2) return 0.48;
    if (level === 3) return 0.72;
    return 1.0;
  }

  private headlineText(): string {
    if (!this.daysData) return '';
    if (this.pickedDate) {
      const hit = this.daysData.days.find((d) => d.date === this.pickedDate);
      if (hit) return this.pickedDate + ' · ' + TokenFormat.count(hit.tokens.total);
    }
    const todayCount = this.hoursData && this.hoursData.stored !== false && this.hoursData.pace
      ? this.hoursData.pace.today
      : sumLastDaysTokens(this.daysData.days, 1).total;
    const monthCount = sumLastDaysTokens(this.daysData.days, 30).total;
    return tr('token_pace_today_line')
      .replace('{today}', TokenFormat.count(todayCount))
      .replace('{month}', TokenFormat.count(monthCount));
  }

  @Builder devSplitBar(split: ProjectGroupSplitSummary) {
    Column({ space: Tokens.spaceXxs }) {
      Row({ space: 2 }) {
        if (split.developmentShare > 0) {
          Blank()
            .height(5)
            .layoutWeight(Math.max(1, Math.round(split.developmentShare * 100)))
            .backgroundColor(Colors.link)
            .borderRadius(3)
        }
        if (split.otherShare > 0) {
          Blank()
            .height(5)
            .layoutWeight(Math.max(1, Math.round(split.otherShare * 100)))
            .backgroundColor(Colors.teal)
            .borderRadius(3)
        }
        if (split.unknownAndNotSplitShare > 0) {
          Blank()
            .height(5)
            .layoutWeight(Math.max(1, Math.round(split.unknownAndNotSplitShare * 100)))
            .backgroundColor(Colors.tertiary)
            .borderRadius(3)
        }
      }
      .width('100%')
      .height(5)
      .backgroundColor(Colors.control)
      .borderRadius(3)
      .clip(true)

      Flex({
        wrap: FlexWrap.Wrap,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Row({ space: 4 }) {
          Circle().width(6).height(6).fill(Colors.link)
          Text(tr('token_pace_group_development') + ' ' + formatSharePercent(split.developmentShare * 100))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
        }
        Row({ space: 4 }) {
          Circle().width(6).height(6).fill(Colors.teal)
          Text(tr('token_pace_group_other') + ' ' + formatSharePercent(split.otherShare * 100))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
        }
      }
      .width('100%')
    }
    .width('100%')
    .id('welcome.token_card.dev_split')
  }

  build() {
    if (this.daysData && this.daysData.stored && this.heatmap.columns.length > 0) {
      Column({ space: Tokens.spaceS }) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: Tokens.spaceS }) {
            Column({ space: 2 }) {
              Text(tr('token_pace_card_title'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.secondary)
              Text(this.headlineText())
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontWeight(FontWeight.Bold)
                .fontColor(Colors.ink)
                .fontFeature(Tokens.tabularNumerals)
                .maxLines(2)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)

            if (this.paceSummary()) {
              PersonaStatusPill({
                tone: this.paceBadgeTone(this.paceSummary()!),
                label: this.paceBadgeLabel(this.paceSummary()!),
                identity: 'welcome.token_card.pace'
              })
            }

            SymbolGlyph(Symbols.expand)
              .fontSize('12vp')
              .fontColor([Colors.tertiary])
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .alignItems(VerticalAlign.Center)
        }
        .width('100%')
        .padding(0)
        .backgroundColor(Color.Transparent)
        .onClick(() => {
          Haptics.tap();
          this.onExpand();
        })
        .id('welcome.token_card.header')

        Row({ space: 2 }) {
          ForEach(this.heatmap.columns, (col: HeatmapCell[], colIdx: number) => {
            Column({ space: 2 }) {
              ForEach(col, (cell: HeatmapCell, rowIdx: number) => {
                if (cell.level < 0 || !cell.date) {
                  Blank().width('100%').aspectRatio(1)
                } else {
                  Row()
                    .width('100%')
                    .aspectRatio(1)
                    .backgroundColor(this.heatCellColor(cell.level))
                    .opacity(this.heatCellOpacity(cell.level))
                    .borderRadius(3)
                    .border({
                      width: this.pickedDate === cell.date ? 1.5 : cell.isToday ? 1 : 0,
                      color: this.pickedDate === cell.date || cell.isToday ? Colors.ink : Color.Transparent,
                      radius: 3
                    })
                    .onClick(() => {
                      Haptics.tap();
                      this.pickedDate = this.pickedDate === cell.date ? '' : (cell.date || '');
                    })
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
        .id('welcome.token_card.grid')

        if (this.groupSplit() && this.groupSplit()!.totalTokens > 0) {
          this.devSplitBar(this.groupSplit()!)
        }
      }
      .width('100%')
      .padding(Tokens.spaceM)
      .backgroundColor(Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.env.dark),
        radius: PhoneStyle.cardRadius
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .id('welcome.token_card')
    }
  }
}
