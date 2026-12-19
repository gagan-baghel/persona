import { LengthMetrics } from '@kit.ArkUI';
import {
  gitReviewFilePatch,
  isInsideWorkspace,
  parseGitReviewResponse,
  relativeWorkspacePath,
  turnReviewInsideFiles
} from '../core/TurnChanges';
import type { GitReviewFile } from '../core/TurnChanges';
import type { TurnChangedFile, TurnChangeSet } from '../core/WorkPresentation';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type { ClientModel } from '../models/ClientModel';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { WorkspacePatch } from './WorkspacePatch';

/**
 * Multi-file turn changes review sheet driven by `GET /api/v1/machines/{mid}/git/review`,
 * with per-file navigation, out-of-workspace / no-git-review FileViewer fallback, and large-diff reload.
 */
@ComponentV2
export struct TurnReviewSheet {
  @Require @Param model: ClientModel;
  @Require @Param changes: TurnChangeSet;
  @Require @Param machineId: string;
  @Require @Param cwd: string;
  @Require @Param canReview: boolean;
  @Param initialTargetPath: string = '';
  @Event onOpenFile: (path: string) => void = (_path: string): void => {};
  @Event onClose: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private selectedPath: string = '';
  @Local private loading: boolean = false;
  @Local private loadingSingle: boolean = false;
  @Local private errorText: string = '';
  @Local private reviewFiles: GitReviewFile[] = [];
  private loadSeq: number = 0;

  aboutToAppear(): void {
    this.selectInitialFile();
    void this.fetchReview();
  }

  @Monitor('changes', 'initialTargetPath')
  inputsChanged(): void {
    this.selectInitialFile();
    void this.fetchReview();
  }

  private selectInitialFile(): void {
    if (this.initialTargetPath && this.changes.files.some((f: TurnChangedFile) => f.path === this.initialTargetPath)) {
      this.selectedPath = this.initialTargetPath;
    } else if (this.changes.files.length > 0 && !this.changes.files.some((f: TurnChangedFile) => f.path === this.selectedPath)) {
      this.selectedPath = this.changes.files[0].path;
    }
  }

  private currentChangeFile(): TurnChangedFile | undefined {
    return this.changes.files.find((f: TurnChangedFile) => f.path === this.selectedPath) ?? this.changes.files[0];
  }

  private matchingReviewFile(change: TurnChangedFile | undefined): GitReviewFile | undefined {
    if (!change) return undefined;
    const rel = relativeWorkspacePath(this.cwd, change.path);
    return this.reviewFiles.find((rf: GitReviewFile) => rf.path === rel || rf.path === change.path || rf.path === change.shown);
  }

  private async fetchReview(): Promise<void> {
    if (!this.canReview || !this.machineId || !this.cwd) {
      this.reviewFiles = [];
      this.loading = false;
      return;
    }
    const insidePaths = turnReviewInsideFiles(this.changes, this.cwd);
    if (insidePaths.length === 0) {
      this.reviewFiles = [];
      this.loading = false;
      return;
    }
    const ticket = ++this.loadSeq;
    this.loading = true;
    this.errorText = '';
    try {
      const raw = await this.model.repo().gitReview(this.machineId, this.cwd, insidePaths);
      if (ticket !== this.loadSeq) return;
      const parsed = parseGitReviewResponse(raw as Object);
      this.reviewFiles = parsed.files.slice();
    } catch (err) {
      if (ticket !== this.loadSeq) return;
      this.errorText = err instanceof Error && err.message ? err.message : tr('turn_review_unavailable');
      this.reviewFiles = [];
    } finally {
      if (ticket === this.loadSeq) this.loading = false;
    }
  }

  private async fetchSingleFile(change: TurnChangedFile): Promise<void> {
    if (!this.canReview || !this.machineId || !this.cwd) return;
    const rel = relativeWorkspacePath(this.cwd, change.path);
    if (!rel) return;
    const ticket = ++this.loadSeq;
    this.loadingSingle = true;
    try {
      const raw = await this.model.repo().gitReview(this.machineId, this.cwd, [rel]);
      if (ticket !== this.loadSeq) return;
      const parsed = parseGitReviewResponse(raw as Object);
      const updated = parsed.files.find((rf: GitReviewFile) => rf.path === rel || rf.path === change.path);
      if (updated) {
        const next = this.reviewFiles.filter((rf: GitReviewFile) => rf.path !== updated.path);
        next.push(updated);
        this.reviewFiles = next;
      }
    } catch (_) {
    } finally {
      if (ticket === this.loadSeq) this.loadingSingle = false;
    }
  }

  private statusBadgeLabel(rf: GitReviewFile): string {
    if (rf.status === 'added' || rf.untracked) return tr('turn_review_status_added');
    if (rf.status === 'deleted') return tr('turn_review_status_deleted');
    if (rf.status === 'renamed') return tr('turn_review_status_renamed');
    return tr('turn_review_status_modified');
  }

  @Builder fileChip(file: TurnChangedFile, selected: boolean) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: Tokens.spaceXs }) {
        Text(file.shown)
          .fontFamily('monospace')
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontWeight(selected ? FontWeight.Medium : FontWeight.Normal)
          .fontColor(selected ? Colors.link : Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .constraintSize({ maxWidth: 200 })
        if (file.exact && file.additions > 0) {
          Text('+' + String(file.additions))
            .fontFamily('monospace')
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.diffAdded)
        }
        if (file.exact && file.deletions > 0) {
          Text('-' + String(file.deletions))
            .fontFamily('monospace')
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.diffRemoved)
        }
      }
    }
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
    .backgroundColor(selected ? Colors.selection : Colors.surface)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: selected ? Colors.link : PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCapsule
    })
    .onClick((): void => {
      Haptics.selection();
      this.selectedPath = file.path;
    })
    .id('turn_review.file_tab.' + file.shown)
  }

  @Builder openFileBanner(change: TurnChangedFile, reason: string) {
    Column({ space: Tokens.spaceS }) {
      Text(reason)
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
        .wordBreak(WordBreak.BREAK_WORD)
        .width('100%')
      Button(tr('turn_review_open_file'), { type: ButtonType.Capsule })
        .constraintSize({ minHeight: Tokens.controlBar })
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
        .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary'))
        .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .fontColor(Colors.onAction)
        .backgroundColor(Colors.action)
        .onClick((): void => {
          Haptics.tap();
          this.onOpenFile(change.path);
        })
        .id('turn_review.open_file')
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Column({ space: 2 }) {
          Text(tr('turn_review_title'))
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
          Text(tr('turn_review_files_count').replace('{count}', String(this.changes.files.length)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)

        if (this.currentChangeFile()) {
          Button(tr('turn_review_open_file'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.link)
            .backgroundColor(Colors.selection)
            .onClick((): void => {
              const target = this.currentChangeFile();
              if (target) {
                Haptics.tap();
                this.onOpenFile(target.path);
              }
            })
            .id('turn_review.header.open_file')
        }
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize('16vp').fontColor([Colors.ink])
        }
        .width(Tokens.controlBar)
        .height(Tokens.controlBar)
        .padding(0)
        .backgroundColor(Colors.control)
        .accessibilityText(tr('close'))
        .onClick((): void => this.onClose())
        .id('turn_review.close')
      }.width('100%').alignItems(VerticalAlign.Center)

      if (this.changes.files.length > 0) {
        Scroll() {
          Row({ space: Tokens.spaceXs }) {
            ForEach(this.changes.files.slice(), (file: TurnChangedFile) => {
              this.fileChip(file, file.path === this.selectedPath)
            }, (file: TurnChangedFile) => file.path + ':' + (file.path === this.selectedPath ? '1' : '0') + ':' + String(file.additions) + ':' + String(file.deletions) + ':' + (file.exact ? '1' : '0'))
          }
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Auto)
        .width('100%')
      }

      if (this.currentChangeFile()) {
        Column({ space: Tokens.spaceS }) {
          if (this.loading) {
            Row({ space: Tokens.spaceS }) {
              LoadingProgress().width(18).height(18).color(Colors.secondary)
              Text(tr('loading'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }.padding(Tokens.spaceM)
          } else if (!this.canReview) {
            this.openFileBanner(this.currentChangeFile()!, tr('turn_review_unavailable'))
          } else if (!isInsideWorkspace(this.cwd, this.currentChangeFile()!.path)) {
            this.openFileBanner(this.currentChangeFile()!, tr('turn_review_outside_workspace'))
          } else if (this.errorText) {
            this.openFileBanner(this.currentChangeFile()!, this.errorText)
          } else if (this.matchingReviewFile(this.currentChangeFile())) {
            Column({ space: Tokens.spaceXs }) {
              Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                Text(this.statusBadgeLabel(this.matchingReviewFile(this.currentChangeFile())!))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.link)
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
                  .backgroundColor(Colors.selection)
                  .borderRadius(Tokens.radiusCapsule)
                if (this.matchingReviewFile(this.currentChangeFile())!.generated) {
                  Text(tr('turn_review_generated'))
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
                    .backgroundColor(Colors.control)
                    .borderRadius(Tokens.radiusCapsule)
                }
                Text(this.matchingReviewFile(this.currentChangeFile())!.path)
                  .fontFamily('monospace')
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.ink)
                  .wordBreak(WordBreak.BREAK_WORD)
                  .flexGrow(1)
              }.width('100%')

              if (this.matchingReviewFile(this.currentChangeFile())!.binary) {
                this.openFileBanner(this.currentChangeFile()!, tr('turn_review_binary'))
              } else if (this.matchingReviewFile(this.currentChangeFile())!.refused) {
                this.openFileBanner(this.currentChangeFile()!, tr('turn_review_refused'))
              } else if (this.matchingReviewFile(this.currentChangeFile())!.big &&
                this.matchingReviewFile(this.currentChangeFile())!.hunks.length === 0) {
                Column({ space: Tokens.spaceS }) {
                  Text(tr('turn_review_big_hint'))
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontColor(Colors.secondary)
                    .width('100%')
                  Button(tr('turn_review_load_patch'), { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
                    .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                    .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                    .fontColor(Colors.onAction)
                    .backgroundColor(Colors.action)
                    .enabled(!this.loadingSingle)
                    .onClick((): void => {
                      const target = this.currentChangeFile();
                      if (target) void this.fetchSingleFile(target);
                    })
                    .id('turn_review.load_single')
                }.width('100%').alignItems(HorizontalAlign.Start).padding(Tokens.spaceM).backgroundColor(Colors.surface).borderRadius(Tokens.radiusCard)
              } else if (gitReviewFilePatch(this.matchingReviewFile(this.currentChangeFile())!)) {
                WorkspacePatch({
                  patch: gitReviewFilePatch(this.matchingReviewFile(this.currentChangeFile())!),
                  fileOnly: true,
                  compact: true
                })
                  .width('100%')
                  .layoutWeight(1)
              } else {
                this.openFileBanner(this.currentChangeFile()!, tr('turn_review_no_hunks'))
              }
            }
            .width('100%')
            .layoutWeight(1)
          } else {
            this.openFileBanner(this.currentChangeFile()!, tr('turn_review_no_hunks'))
          }
        }
        .width('100%')
        .layoutWeight(1)
      }
    }
    .width('100%')
    .height('100%')
    .padding(Tokens.page)
    .backgroundColor(Colors.sheetBackground)
    .id('turn_review.sheet')
  }
}
