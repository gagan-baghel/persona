import { LengthMetrics } from '@kit.ArkUI';
import { Symbols } from '../design/Symbols';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { MotionTokens } from '../core/MotionTokens';
import type {
  HubReadinessStepInput,
  OnboardingPersistenceState,
  OnboardingReadinessState,
  OnboardingStepAction
} from '../core/OnboardingReadiness';
import {
  computeOnboardingReadiness,
  defaultOnboardingPersistence,
  ONBOARDING_VIEW_STORAGE_KEY,
  parseOnboardingPersistence,
  reconcileOnboardingChecklist,
  resetOnboardingChecklistForUnpair,
  shouldDockChecklistSideBySide
} from '../core/OnboardingReadiness';
import { CraftDualShadowUnderlay, CraftSpecularTopRim, PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { ResourceRow, Wire } from '../models/Wire';
import { nativeEnvironment, NativeEnvironment } from '../platform/NativeEnvironment';
import { Haptics } from '../platform/Haptics';
import { TokenCalendarCard } from './TokenCalendarCard';
import {
  buildOnboardingSnapshot,
  OnboardingChecklist,
  saveOnboardingPersistence
} from './OnboardingChecklist';
import { ReadinessHomeCard } from './ReadinessHomeCard';
import { ShellNeedsYou } from './ShellNeedsYou';

class WelcomeSuggestion {
  id: string;
  title: string;
  prompt: string;
  local: boolean;
  needs: string[];
  constructor(id: string, title: string, prompt: string, local: boolean = false, needs: string[] = []) {
    this.id = id; this.title = title; this.prompt = prompt; this.local = local; this.needs = needs;
  }
}

function builtInQuestions(): WelcomeSuggestion[] {
  return ['agenda', 'mail', 'agents', 'lark'].map((id: string) => {
    const title = tr('phone_chat_ask_' + id);
    return new WelcomeSuggestion(id, title, title, false, id === 'agenda' ? ['phone_calendar'] : []);
  });
}

function readinessQuestions(result: Record<string, Object>): WelcomeSuggestion[] {
  const seen = new Set<string>(), questions: WelcomeSuggestion[] = [];
  for (const item of Wire.rows(result, 'suggestions')) {
    const id = Wire.text(item, 'id'), title = Wire.text(item, 'title');
    if (!id || !title || seen.has(id)) continue;
    seen.add(id);
    questions.push(new WelcomeSuggestion(id, title, Wire.text(item, 'prompt') || title, Wire.bool(item, 'local'), Wire.strings(item, 'needs')));
  }
  return questions.length ? questions : builtInQuestions();
}

function parseHubReadinessSteps(
  result: Record<string, Object>,
  lookupMachineName?: (id: string) => string
): HubReadinessStepInput[] {
  const out: HubReadinessStepInput[] = [];
  const rawTopMachine = result['machine'] as Record<string, Object> | undefined;
  const topMachineId = rawTopMachine && typeof rawTopMachine === 'object' ? Wire.text(rawTopMachine, 'id') : '';
  const topMachineName = rawTopMachine && typeof rawTopMachine === 'object' ? Wire.text(rawTopMachine, 'name') : '';
  for (const item of Wire.rows(result, 'steps')) {
    const id = Wire.text(item, 'id');
    const state = Wire.text(item, 'state');
    if (!id || !state) continue;
    const stepMachine = Wire.text(item, 'machine');
    let machineName = '';
    if (stepMachine && topMachineId && stepMachine === topMachineId && topMachineName) {
      machineName = topMachineName;
    } else if (stepMachine && typeof lookupMachineName === 'function') {
      const resolved = (lookupMachineName(stepMachine) || '').trim();
      if (resolved && resolved !== stepMachine) machineName = resolved;
    } else if (!stepMachine && topMachineName) {
      machineName = topMachineName;
    }
    out.push({
      id,
      state,
      code: Wire.text(item, 'code'),
      title: Wire.text(item, 'title'),
      detail: Wire.text(item, 'detail'),
      machine: stepMachine,
      machineName
    });
  }
  return out;
}

@ComponentV2
export struct AssistantWelcome {
  @Require @Param model: ClientModel;
  @Param canAsk: boolean = true;
  @Event onPlace: (name: string) => void = () => {};
  @Event onAsk: (prompt: string) => void = () => {};
  @Event onOpenResource: (row: ResourceRow) => void = (_row: ResourceRow) => {};
  @Event onFocusComposer: () => void = () => {};
  @Local suggestions: WelcomeSuggestion[] = [];
  @Local help: WelcomeSuggestion | undefined;
  @Local helpShown: boolean = false;
  @Local environment: NativeEnvironment = nativeEnvironment;
  @Local contentWidth: number = 360;
  @Local private pressedSuggestion: string = '';
  @Local private pressedPlace: string = '';
  @Local private onboardingPersistence: OnboardingPersistenceState = defaultOnboardingPersistence();
  @Local private hubReadinessSteps: HubReadinessStepInput[] = [];
  @Local private hubReadinessDismissed: boolean = false;
  @Local private hubReadinessLoaded: boolean = false;
  @Local private checklistSheetOpen: boolean = false;
  private persistenceLoaded: boolean = false;
  private persistenceRevision: number = 0;
  private revision: number = 0;
  private ownerKey: string = '';

  aboutToAppear(): void { this.reload(); this.loadOnboardingPersistence(); }
  aboutToDisappear(): void { this.revision++; this.persistenceRevision++; this.ownerKey = ''; this.helpShown = false; this.checklistSheetOpen = false; }
  @Monitor('model.profile', 'model.selected', 'model.connected', 'model.features')
  contextChanged(): void { this.reload(); this.loadOnboardingPersistence(); }

  @Monitor('hubReadinessLoaded')
  hubReadinessLoadedChanged(): void {
    if (this.hubReadinessLoaded) {
      this.reconcileOnboardingState(this.model, this.revision);
    }
  }

  @Computed get onboardingState(): OnboardingReadinessState {
    return computeOnboardingReadiness(
      buildOnboardingSnapshot(this.model, this.hubReadinessSteps, this.hubReadinessDismissed),
      this.onboardingPersistence
    );
  }

  @Computed get dockChecklistBeside(): boolean {
    return this.mainConversation() && shouldDockChecklistSideBySide(
      this.contentWidth,
      this.environment.foldPosture,
      this.onboardingState.showHomeCard
    );
  }

  private targetKey(): string { return JSON.stringify([this.model.scope(), this.model.connectionGeneration(), this.model.target()]); }
  private async reload(): Promise<void> {
    const revision = ++this.revision, owner = this.model, key = this.targetKey();
    this.ownerKey = key; this.helpShown = false; this.help = undefined; this.suggestions = [];
    this.hubReadinessSteps = [];
    this.hubReadinessDismissed = false;
    this.hubReadinessLoaded = false;
    if (!owner.connected) return;
    if (!owner.features.includes('assistant_readiness')) {
      this.suggestions = builtInQuestions();
      this.hubReadinessLoaded = true;
      return;
    }
    try {
      const result = await owner.repo().call('/api/v1/assistant/readiness');
      if (revision === this.revision && this.model === owner && this.targetKey() === key) {
        this.suggestions = readinessQuestions(result);
        const lookup = typeof owner.machineName === 'function' ? (id: string): string => owner.machineName(id) : undefined;
        this.hubReadinessSteps = parseHubReadinessSteps(result, lookup);
        this.hubReadinessDismissed = Wire.bool(result, 'dismissed');
        this.hubReadinessLoaded = true;
      }
    } catch (_) {
      if (revision === this.revision && this.model === owner && this.targetKey() === key) this.suggestions = builtInQuestions();
    }
  }

  private greeting(): string {
    const hour = new Date().getHours();
    return tr(hour >= 5 && hour < 11 ? 'welcome_morning' : hour >= 11 && hour < 18 ? 'welcome_afternoon' : 'welcome_evening');
  }
  private mainConversation(): boolean {
    return !this.model.mainId || this.model.selected.id === this.model.mainId &&
      (!this.model.mainMachineId || this.model.selected.machine === this.model.mainMachineId);
  }
  private questionSymbol(id: string): Resource {
    if (id === 'today' || id === 'agenda') return Symbols.calendar;
    if (id === 'connect_mail' || id === 'mail') return Symbols.inbox;
    if (id === 'largest_folders') return Symbols.folder;
    if (id === 'agents') return Symbols.machine;
    if (id === 'how_to_connect_model') return Symbols.gear;
    if (id === 'what_can_you_do') return $r('sys.symbol.questionmark_circle');
    return Symbols.persona;
  }
  private choose(item: WelcomeSuggestion): void {
    if (!this.model.connected || this.ownerKey !== this.targetKey() || !this.suggestions.includes(item)) return;
    if (item.local) { this.help = item; this.helpShown = true; return; }
    if (!this.canAsk) return;
    if (item.needs.length) this.getUIContext().getPromptAction().showToast({ message: tr('phone_chat_phone_read') });
    this.onAsk(item.prompt);
  }
  @Builder question(item: WelcomeSuggestion) {
    Button({type:ButtonType.Normal}) {
      Column({space:12}) {
        Row() {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph(this.questionSymbol(item.id)).fontSize('18vp').fontColor([this.questionTint(item.id)])
          }
            .width(Tokens.controlCompact)
            .height(Tokens.controlCompact)
            .borderRadius(Tokens.radiusControl)
            .backgroundColor(this.questionWell(item.id))
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.environment.dark), radius: Tokens.radiusControl })
          Blank().layoutWeight(1)
          SymbolGlyph($r('sys.symbol.arrow_up_right')).fontSize('12vp').fontColor([Colors.tertiary]).accessibilityLevel('no')
        }.width('100%').alignItems(VerticalAlign.Top)
        Text(item.title)
          .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.environment.fontScale, this.environment.isCompactSlab))
          .fontWeight(FontWeight.Medium).fontColor(Colors.ink)
          .width('100%').textAlign(TextAlign.Start).maxLines(3).textOverflow({ overflow: TextOverflow.Ellipsis })
      }.width('100%').constraintSize({ minHeight: this.environment.isCompactSlab ? 96 : 106 }).alignItems(HorizontalAlign.Start).justifyContent(FlexAlign.SpaceBetween).padding(14)
    }.width('100%').padding(0)
      .backgroundColor(Colors.styleCard || Colors.codeSurface)
      .background(this.suggestionDualShadowUnderlay)
      .overlay(this.suggestionSpecularTopRim(), { align: Alignment.Top })
      .borderRadius(Tokens.radiusCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: PhoneStyle.cardBorder(this.environment.dark),
        radius: Tokens.radiusCard
      })
      .shadow(PhoneStyle.cardElevation(this.environment.dark))
      .scale({
        x: this.pressedSuggestion === item.id ? MotionTokens.pressScale : 1,
        y: this.pressedSuggestion === item.id ? MotionTokens.pressScale : 1
      })
      .animation(Motion.release(this.environment.reduceMotion))
      .onTouch((event: TouchEvent) => {
        ButtonStyles.handlePressTouch(event, (pressed: boolean) => {
          if (pressed) this.pressedSuggestion = item.id;
          else if (this.pressedSuggestion === item.id) this.pressedSuggestion = '';
        });
      })
      .accessibilityText(item.title).enabled(item.local || this.canAsk)
      .onClick(() => { Haptics.tap(); this.choose(item); }).id('welcome.suggestion.' + item.id)
  }
  @Builder suggestionDualShadowUnderlay() {
    CraftDualShadowUnderlay({
      radius: Tokens.radiusCard,
      fillColor: Colors.styleCard || Colors.codeSurface,
      tier: 'card'
    })
  }
  @Builder suggestionSpecularTopRim() {
    CraftSpecularTopRim({ radius: Tokens.radiusCard })
  }
  private questionTint(id: string): ResourceColor {
    if (id === 'today' || id === 'agenda') return Colors.needsMark;
    if (id === 'connect_mail' || id === 'mail') return Colors.ai;
    if (id === 'largest_folders') return Colors.workingMark;
    if (id === 'agents') return Colors.teal;
    if (id === 'lark') return Colors.positive;
    return Colors.link;
  }
  private questionWell(id: string): ResourceColor {
    if (id === 'today' || id === 'agenda') return Colors.needsWash;
    if (id === 'connect_mail' || id === 'mail') return Colors.aiWash;
    if (id === 'largest_folders') return Colors.workingWash;
    if (id === 'agents') return Colors.tealWash;
    if (id === 'lark') return Colors.unreadWash;
    return Colors.accentWell;
  }
  private placeTint(key: string): ResourceColor {
    if (key === 'projects') return Colors.workingMark;
    if (key === 'inbox') return Colors.ai;
    return Colors.positive;
  }
  @Builder helpSheet() {
    Column({ space: Tokens.page }) {
      Text(tr(this.help?.id === 'how_to_connect_model' ? 'phone_chat_help_model' : 'phone_chat_help_skills'))
        .fontSize(Tokens.typeSize('bodyUi', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .lineHeight(Tokens.typeLineHeightVp('bodyUi', this.environment.fontScale, this.environment.isCompactSlab))
        .fontColor(Colors.ink).width('100%')
      if (this.help?.id === 'how_to_connect_model') {
        Button(tr('open_settings'))
          .constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonPrimary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .onClick(() => {
            if (this.ownerKey !== this.targetKey()) return;
            this.helpShown = false; this.onPlace('settings');
          }).id('welcome.help.settings')
      }
    }.width('100%').padding({ left: 20, right: 20, top: 14, bottom: 32 }).alignItems(HorizontalAlign.Start).id('welcome.help')
  }
  private loadOnboardingPersistence(): void {
    const owner = this.model;
    const revision = ++this.persistenceRevision;
    const reloadRev = this.revision;
    this.persistenceLoaded = false;
    this.onboardingPersistence = resetOnboardingChecklistForUnpair();
    if (!owner.profile?.id || typeof owner.captureView !== 'function') {
      this.persistenceLoaded = true;
      return;
    }
    owner.captureView(ONBOARDING_VIEW_STORAGE_KEY).read().then((raw: string) => {
      if (revision === this.persistenceRevision && this.model === owner) {
        this.onboardingPersistence = parseOnboardingPersistence(raw);
        this.persistenceLoaded = true;
        this.reconcileOnboardingState(owner, reloadRev);
      }
    }).catch(() => {
      if (revision === this.persistenceRevision && this.model === owner) {
        this.persistenceLoaded = true;
      }
    });
  }

  private reconcileOnboardingState(owner: ClientModel, revision: number): void {
    if (!this.persistenceLoaded || revision !== this.revision || this.model !== owner || !owner.profile?.id) return;
    const readinessSettled = this.hubReadinessLoaded || (owner.connected && !owner.features.includes('assistant_readiness'));
    if (!readinessSettled) return;
    const snapshot = buildOnboardingSnapshot(owner, this.hubReadinessSteps, this.hubReadinessDismissed);
    const next = reconcileOnboardingChecklist(snapshot, this.onboardingPersistence, true);
    if (
      next.phase !== this.onboardingPersistence.phase ||
      next.dismissed !== this.onboardingPersistence.dismissed ||
      next.completedAt !== this.onboardingPersistence.completedAt
    ) {
      this.onboardingPersistence = next;
      saveOnboardingPersistence(owner, next).catch(() => {});
    }
  }

  private handleOnboardingAction(action: OnboardingStepAction): void {
    this.checklistSheetOpen = false;
    if (action === 'hub') {
      this.onPlace('hub');
      return;
    }
    if (action === 'devices') {
      this.onPlace('devices');
      return;
    }
    if (action === 'notifications') {
      this.onPlace('notification_settings');
      return;
    }
    if (action === 'models') {
      this.onPlace('settings');
      return;
    }
    if (action === 'first_chat') {
      const starter = this.canAsk ? this.suggestions.find((item: WelcomeSuggestion) => !item.local) : undefined;
      if (starter) {
        this.onAsk(starter.prompt);
      } else {
        this.onFocusComposer();
      }
    }
  }

  private dismissOnboarding(): void {
    const next: OnboardingPersistenceState = {
      dismissed: true,
      completedAt: this.onboardingPersistence.completedAt,
      acknowledgedNotificationStep: this.onboardingPersistence.acknowledgedNotificationStep,
      phase: 'closed'
    };
    this.onboardingPersistence = next;
    this.checklistSheetOpen = false;
    saveOnboardingPersistence(this.model, next).catch(() => {});
  }

  private completeOnboarding(): void {
    const next: OnboardingPersistenceState = {
      dismissed: true,
      completedAt: Date.now(),
      acknowledgedNotificationStep: true,
      phase: 'closed'
    };
    this.onboardingPersistence = next;
    this.checklistSheetOpen = false;
    saveOnboardingPersistence(this.model, next).catch(() => {});
  }

  @Builder checklistSheet() {
    OnboardingChecklist({
      model: this.model,
      hubSteps: this.hubReadinessSteps,
      fromSettings: false,
      inlineDocked: false,
      persistence: this.onboardingPersistence,
      onStepAction: (action: OnboardingStepAction) => this.handleOnboardingAction(action),
      onDismiss: () => this.dismissOnboarding(),
      onComplete: () => this.completeOnboarding(),
      onClose: () => { this.checklistSheetOpen = false; }
    })
  }
  @Builder primaryWelcomeColumn() {
    Column({space: this.environment.isCompactSlab ? 16 : 20}) {
      Column({space:12}) {
        Image(this.environment.dark ? $r('app.media.welcome_app_icon_dark') : $r('app.media.welcome_app_icon'))
          .width(52).height(52).borderRadius(14).objectFit(ImageFit.Cover)
          .shadow(PhoneStyle.cardElevation(this.environment.dark))
          .accessibilityLevel('no')
        Column({space:Tokens.spaceSm}) {
          Text(this.greeting())
            .fontSize(Tokens.typeSize('display', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('display'))
            .maxFontScale(Tokens.typeMaxScale('display'))
            .lineHeight(Tokens.typeLineHeightVp('display', this.environment.fontScale, this.environment.isCompactSlab))
            .fontWeight(FontWeight.Bold).letterSpacing(-0.4).fontColor(Colors.ink).width('100%')
          Text(tr(this.mainConversation() ? 'phone_chat_intro_main' : 'phone_chat_intro_side'))
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.environment.fontScale, this.environment.isCompactSlab))
            .fontColor(Colors.secondary).width('100%')
        }.width('100%').alignItems(HorizontalAlign.Start)
      }.width('100%').alignItems(HorizontalAlign.Start)

      if (this.mainConversation() && !this.dockChecklistBeside && this.onboardingState.showHomeCard) {
        ReadinessHomeCard({
          state: this.onboardingState,
          onAction: (action: OnboardingStepAction) => this.handleOnboardingAction(action),
          onOpenChecklist: () => { this.checklistSheetOpen = true; },
          onDismiss: () => this.dismissOnboarding()
        })
      }

      if (this.suggestions.length) {
        GridRow({columns: this.contentWidth >= 300 && this.environment.fontScale < 1.5 ? 2 : 1, gutter: { x: 10, y: 10 }}) {
          ForEach(this.suggestions, (item: WelcomeSuggestion) => {
            GridCol({span:1}) { this.question(item) }
          }, (item: WelcomeSuggestion) => item.id)
        }.width('100%')
      }
      if (this.mainConversation()) {
        ShellNeedsYou({
          model: this.model,
          maxVisible: 3,
          onOpenRow: (row: ResourceRow) => this.onOpenResource(row),
          onOpenPlace: (place: string) => this.onPlace(place)
        })
        TokenCalendarCard({
          model: this.model,
          cardWidth: this.contentWidth,
          onExpand: () => this.onPlace('token_usage')
        })
      }
      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(8), cross: LengthMetrics.vp(8) } }) {
        ForEach(['projects','inbox','todo'], (key: string) => {
          Button({type:ButtonType.Capsule}) {
            Row({space:Tokens.spaceSm}) {
              SymbolGlyph(key === 'projects' ? Symbols.folder : key === 'inbox' ? Symbols.inbox : Symbols.check)
                .fontSize('14vp').fontColor([this.placeTint(key)])
              Text(tr(key === 'todo' ? 'todos' : key))
                .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                .fontWeight(FontWeight.Medium).fontColor(Colors.ink)
            }
          }.padding({left:Tokens.spaceM,right:14,top:Tokens.spaceS,bottom:Tokens.spaceS}).constraintSize({minHeight:Tokens.controlBar})
            .backgroundColor(Colors.styleCard || Colors.codeSurface)
            .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.environment.dark), radius: Tokens.radiusCapsule })
            .shadow(PhoneStyle.cardElevation(this.environment.dark))
            .scale({
              x: this.pressedPlace === key ? MotionTokens.pressScale : 1,
              y: this.pressedPlace === key ? MotionTokens.pressScale : 1
            })
            .animation(Motion.release(this.environment.reduceMotion))
            .onTouch((event: TouchEvent) => {
              ButtonStyles.handlePressTouch(event, (pressed: boolean) => {
                if (pressed) this.pressedPlace = key;
                else if (this.pressedPlace === key) this.pressedPlace = '';
              });
            })
            .onClick(() => { Haptics.tap(); this.onPlace(key); }).id('welcome.' + key)
        }, (key: string) => key)
      }.width('100%')
    }.alignItems(HorizontalAlign.Start).width('100%')
  }
  build() {
    Stack() {
      Column() {
        if (this.dockChecklistBeside) {
          Row({ space: 20 }) {
            Column() {
              this.primaryWelcomeColumn()
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)

            Column() {
              OnboardingChecklist({
                model: this.model,
                hubSteps: this.hubReadinessSteps,
                fromSettings: false,
                inlineDocked: true,
                persistence: this.onboardingPersistence,
                onStepAction: (action: OnboardingStepAction) => this.handleOnboardingAction(action),
                onDismiss: () => this.dismissOnboarding(),
                onComplete: () => this.completeOnboarding(),
                onClose: () => { this.checklistSheetOpen = false; }
              })
            }.width(308).flexShrink(0)
          }.width('100%').alignItems(VerticalAlign.Top)
        } else {
          this.primaryWelcomeColumn()
        }
      }.alignItems(HorizontalAlign.Start).width('100%').padding({left:Tokens.page,right:Tokens.page,top:this.environment.isCompactSlab ? 16 : 24,bottom:14})
        .onAreaChange((_old: Area, area: Area) => { const width = Number(area.width); if (width > 0) this.contentWidth = width; })
        .bindSheet($$this.helpShown, this.helpSheet(), { title: { title: this.help?.title || '' }, height: SheetSize.FIT_CONTENT, showClose: true })
        .id('chat.welcome')

      Column().width(0).height(0).bindSheet($$this.checklistSheetOpen, this.checklistSheet(), {
        height: SheetSize.LARGE,
        showClose: false,
        dragBar: true,
        backgroundColor: Colors.sheetBackground
      })
    }.width('100%')
  }
}
