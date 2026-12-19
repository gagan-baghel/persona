import { LengthMetrics } from '@kit.ArkUI';
import { shownSessionCloseout } from '../core/Closeout';
import type { CloseoutClaim, SessionCloseoutPresentation, WorkArtifact } from '../core/Closeout';
import type { JsonObject } from '../core/Domain';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Tokens } from '../design/Tokens';

interface CloseoutDidRow {
  readonly key: string;
  readonly text: string;
}

/**
 * Stopped-agent Closeout Card pinned at the top of stopped agent chats, displaying the agent's
 * own closeout report (`did`, `artifacts`, `merged`/`deployed`, `verified`, `next`, `missing`)
 * alongside Hub verification claims (`confirmed` / `contradicted` / `unchecked`) with icon+text.
 */
@ComponentV2
export struct CloseoutCard {
  @Require @Param sessionData: JsonObject;
  @Param startsOpen: boolean = true;
  @Param maxHeight: number = 320;
  @Event onOpenLink: (url: string) => void = (_url: string): void => {};
  @Event onNeedDetail: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private open: boolean = true;
  private requestedDetailKey: string = '';

  private currentSessionKey: string = '';

  aboutToAppear(): void {
    this.syncSessionOpen();
    this.requestDetailIfNeeded();
  }

  @Monitor('sessionData', 'startsOpen')
  sessionChanged(): void {
    this.syncSessionOpen();
    this.requestDetailIfNeeded();
  }

  private syncSessionOpen(): void {
    const sid = typeof this.sessionData['session_id'] === 'string'
      ? this.sessionData['session_id'] as string
      : (typeof this.sessionData['id'] === 'string' ? this.sessionData['id'] as string : '');
    if (this.currentSessionKey !== sid) {
      this.currentSessionKey = sid;
      this.open = this.startsOpen;
    }
  }

  @Computed get presentation(): SessionCloseoutPresentation | undefined {
    return shownSessionCloseout(this.sessionData as Object as Record<string, Object>);
  }

  private requestDetailIfNeeded(): void {
    const p = this.presentation;
    if (!p || !p.missingDetailFields) return;
    const sid = typeof this.sessionData['session_id'] === 'string' ? this.sessionData['session_id'] as string : '';
    const key = sid + ':' + p.closeout.status;
    if (this.requestedDetailKey === key) return;
    this.requestedDetailKey = key;
    this.onNeedDetail();
  }

  private statusLine(p: SessionCloseoutPresentation): string {
    const waiting = p.closeout.waiting || '';
    if (p.closeout.status === 'done') return tr('closeout_status_done');
    if (p.closeout.status === 'blocked') {
      return waiting ? tr('closeout_status_blocked_on').replace('{waiting}', waiting) : tr('closeout_status_blocked');
    }
    return tr('closeout_status_not_done');
  }

  private statusSymbol(p: SessionCloseoutPresentation): Resource {
    if (p.contradicted) return $r('sys.symbol.exclamationmark_triangle_fill');
    if (p.closeout.status === 'done') return $r('sys.symbol.checkmark_circle_fill');
    if (p.closeout.status === 'blocked') return $r('sys.symbol.clock');
    return $r('sys.symbol.exclamationmark_circle_fill');
  }

  private statusColor(p: SessionCloseoutPresentation): ResourceColor {
    if (p.contradicted) return Colors.danger;
    if (p.closeout.status === 'done') return Colors.positive;
    return Colors.secondary;
  }

  private saidText(claim: CloseoutClaim): string {
    if (claim.said === true) return tr('closeout_says_yes');
    if (claim.said === false) return tr('closeout_says_no');
    return tr('closeout_not_said');
  }

  private hubText(subject: 'merged' | 'deployed', claim: CloseoutClaim): string {
    if (claim.state === 'confirmed') return tr('closeout_hub_confirmed');
    if (claim.state === 'contradicted' || claim.state === 'found') {
      if (subject === 'merged') return claim.found === true ? tr('closeout_hub_merged_yes') : tr('closeout_hub_merged_no');
      return claim.found === true ? tr('closeout_hub_deployed_yes') : tr('closeout_hub_deployed_no');
    }
    return tr('closeout_hub_unchecked');
  }

  private hubColor(claim: CloseoutClaim): ResourceColor {
    if (claim.state === 'confirmed' || (claim.state === 'found' && claim.found === true)) return Colors.positive;
    if (claim.state === 'contradicted' || (claim.state === 'found' && claim.found === false)) return Colors.danger;
    return Colors.secondary;
  }

  private hubBg(claim: CloseoutClaim): ResourceColor {
    if (claim.state === 'confirmed' || (claim.state === 'found' && claim.found === true)) return Colors.unreadWash;
    if (claim.state === 'contradicted' || (claim.state === 'found' && claim.found === false)) return Colors.dangerWash;
    return Colors.control;
  }

  @Builder fieldHeading(key: string) {
    Text(tr(key))
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontWeight(FontWeight.Medium)
      .fontColor(Colors.secondary)
      .width('100%')
  }

  @Builder claimRow(labelKey: string, subject: 'merged' | 'deployed', claim: CloseoutClaim, showLocalBadge: boolean = false) {
    Column({ space: Tokens.spaceXxs }) {
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
        Text(tr(labelKey))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.secondary)
        Text(this.saidText(claim))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.ink)
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph(
            claim.state === 'contradicted' || (claim.state === 'found' && claim.found === false)
              ? $r('sys.symbol.exclamationmark_triangle_fill')
              : (claim.state === 'confirmed' || (claim.state === 'found' && claim.found === true))
                ? $r('sys.symbol.checkmark_circle_fill')
                : $r('sys.symbol.minus')
          )
            .fontSize('12vp')
            .fontColor([this.hubColor(claim)])
          Text(this.hubText(subject, claim))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.hubColor(claim))
        }
        .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 3, bottom: 3 })
        .backgroundColor(this.hubBg(claim))
        .borderRadius(Tokens.radiusCapsule)
        .id('closeout.claim.' + subject)

        if (showLocalBadge) {
          Text(tr('closeout_local_deployment'))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 3, bottom: 3 })
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusCapsule)
        }
      }.width('100%')
    }.width('100%')
  }

  @Builder artifactChip(artifact: WorkArtifact) {
    if (artifact.link) {
      Button({ type: ButtonType.Capsule }) {
        Row({ space: Tokens.spaceXs }) {
          SymbolGlyph($r('sys.symbol.arrow_up_right')).fontSize('11vp').fontColor([Colors.link])
          Text(artifact.label)
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.link)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
        }
      }
      .constraintSize({ minHeight: Tokens.controlBar })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
      .backgroundColor(Colors.selection)
      .onClick((): void => {
        Haptics.tap();
        this.onOpenLink(artifact.link!);
      })
      .accessibilityText(artifact.label)
      .id('closeout.artifact.' + artifact.kind + '.' + artifact.label)
    } else {
      Row({ space: Tokens.spaceXs }) {
        Text(artifact.label)
          .fontFamily('monospace')
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.ink)
          .copyOption(CopyOptions.LocalDevice)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .constraintSize({ minHeight: 28 })
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 3, bottom: 3 })
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusCapsule)
      .id('closeout.artifact.' + artifact.kind + '.' + artifact.label)
    }
  }

  private didEntries(lines: readonly string[] | undefined): CloseoutDidRow[] {
    if (!lines || lines.length === 0) return [];
    const counts = new Map<string, number>();
    return lines.map((line: string): CloseoutDidRow => {
      const seen = counts.get(line) ?? 0;
      counts.set(line, seen + 1);
      return { key: line + '#' + String(seen), text: line };
    });
  }

  @Builder detailsBody(p: SessionCloseoutPresentation) {
    Column({ space: Tokens.spaceS }) {
      if (p.closeout.did && p.closeout.did.length > 0) {
        Column({ space: Tokens.spaceXs }) {
          this.fieldHeading('closeout_field_did')
          ForEach(this.didEntries(p.closeout.did), (entry: CloseoutDidRow) => {
            Row({ space: Tokens.spaceSm }) {
              Text('•')
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.secondary)
              Text(entry.text)
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.ink)
                .wordBreak(WordBreak.BREAK_WORD)
                .layoutWeight(1)
            }.width('100%').alignItems(VerticalAlign.Top)
          }, (entry: CloseoutDidRow) => entry.key)
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (p.artifacts.length > 0) {
        Column({ space: Tokens.spaceXs }) {
          this.fieldHeading('closeout_field_artifacts')
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            ForEach(p.artifacts.slice(), (artifact: WorkArtifact) => {
              this.artifactChip(artifact)
            }, (artifact: WorkArtifact) => artifact.kind + ':' + artifact.ref)
          }.width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (p.mergedClaim) {
        this.claimRow('closeout_field_merged', 'merged', p.mergedClaim, false)
      }
      if (p.deployedClaim) {
        this.claimRow('closeout_field_deployed', 'deployed', p.deployedClaim, p.localDeployment)
      }

      if (p.closeout.verified) {
        Column({ space: Tokens.spaceXxs }) {
          this.fieldHeading('closeout_field_verified')
          Text(p.closeout.verified)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (p.closeout.next) {
        Column({ space: Tokens.spaceXxs }) {
          this.fieldHeading('closeout_field_next')
          Text(p.closeout.next)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (p.closeout.missing) {
        Column({ space: Tokens.spaceXxs }) {
          this.fieldHeading('closeout_field_missing')
          Text(p.closeout.missing)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.working)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (p.closeout.delivery) {
        Column({ space: Tokens.spaceXxs }) {
          this.fieldHeading('closeout_field_delivery')
          Text(p.closeout.delivery)
            .fontFamily('monospace')
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }

      if (p.closeout.unblock) {
        Column({ space: Tokens.spaceXxs }) {
          this.fieldHeading('closeout_field_unblock')
          Text(p.closeout.unblock)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .wordBreak(WordBreak.BREAK_WORD)
            .width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  build() {
    if (this.presentation) {
      Column({ space: 0 }) {
        if (this.presentation!.hasDetails) {
          Button({ type: ButtonType.Normal }) {
            Row({ space: Tokens.spaceS }) {
              SymbolGlyph(this.statusSymbol(this.presentation!))
                .fontSize('18vp')
                .fontColor([this.statusColor(this.presentation!)])
                .flexShrink(0)
              Column({ space: 1 }) {
                Text(this.statusLine(this.presentation!))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .wordBreak(WordBreak.BREAK_WORD)
                Text(tr('closeout_own_report'))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
              }
              .alignItems(HorizontalAlign.Start)
              .layoutWeight(1)
              SymbolGlyph(Symbols.down)
                .fontSize('12vp')
                .fontColor([Colors.secondary])
                .rotate({ angle: this.open ? 0 : -90 })
                .animation(Motion.state(this.env.reduceMotion))
                .flexShrink(0)
            }
            .width('100%')
            .alignItems(VerticalAlign.Center)
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
          }
          .width('100%')
          .padding(0)
          .backgroundColor(Color.Transparent)
          .onClick((): void => {
            Haptics.tap();
            Motion.run(this.getUIContext(), Motion.state(this.env.reduceMotion), () => {
              this.open = !this.open;
            });
          })
          .accessibilityText(tr('closeout_title') + ', ' + this.statusLine(this.presentation!) + ', ' + tr('closeout_own_report'))
          .id('closeout.head')
        } else {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph(this.statusSymbol(this.presentation!))
              .fontSize('18vp')
              .fontColor([this.statusColor(this.presentation!)])
            Column({ space: 1 }) {
              Text(this.statusLine(this.presentation!))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              Text(tr('closeout_own_report'))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
            }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          }
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
          .id('closeout.head.static')
        }

        if (this.presentation!.hasDetails && this.open) {
          Divider().strokeWidth(Tokens.divider).color(Colors.divider)
          if (this.maxHeight > 0) {
            Scroll() {
              this.detailsBody(this.presentation!)
            }
            .constraintSize({ maxHeight: this.maxHeight })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceM })
          } else {
            Column() {
              this.detailsBody(this.presentation!)
            }
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceM })
          }
        }
      }
      .width('100%')
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: this.presentation!.contradicted ? Colors.danger : PhoneStyle.cardBorder(this.env.dark),
        radius: Tokens.radiusCard
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))
      .id(this.presentation!.contradicted ? 'closeout.card.contradicted' : 'closeout.card')
    }
  }
}
