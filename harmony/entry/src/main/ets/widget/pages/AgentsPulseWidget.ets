import { Tokens } from '../../design/Tokens';

const cardStorage: LocalStorage = LocalStorage.getShared();

@Entry(cardStorage)
@Component
struct AgentsPulseWidget {
  @LocalStorageProp('needsYouCount') needsYouCount: number = 0;
  @LocalStorageProp('workingCount') workingCount: number = 0;
  @LocalStorageProp('idleCount') idleCount: number = 0;
  @LocalStorageProp('topAgentTitle') topAgentTitle: string = '';
  @LocalStorageProp('topAgentState') topAgentState: string = '';
  @LocalStorageProp('topAgentMachine') topAgentMachine: string = '';
  @LocalStorageProp('topAgentSession') topAgentSession: string = '';
  @LocalStorageProp('topAgentProfile') topAgentProfile: string = '';
  @LocalStorageProp('topAgentManager') topAgentManager: string = '';
  @LocalStorageProp('demoMode') demoMode: boolean = false;

  private openAgents(): void {
    postCardAction(this, {
      action: 'router',
      abilityName: 'EntryAbility',
      params: {
        personaWidgetDest: 'agents'
      }
    });
  }

  private openTopAgent(): void {
    if (this.topAgentMachine && this.topAgentSession) {
      const params: Record<string, Object> = {};
      params['personaWidgetDest'] = 'session';
      params['machine'] = this.topAgentMachine;
      params['session'] = this.topAgentSession;
      if (this.topAgentProfile) params['profile'] = this.topAgentProfile;
      if (this.topAgentManager) params['manager'] = this.topAgentManager;
      postCardAction(this, {
        action: 'router',
        abilityName: 'EntryAbility',
        params: params
      });
      return;
    }
    this.openAgents();
  }

  private triggerRefresh(): void {
    postCardAction(this, {
      action: 'call',
      abilityName: 'EntryAbility',
      params: {
        method: 'refreshWidget'
      }
    });
  }

  @Builder pulseTile(label: Resource, value: number, ink: Resource, wash: Resource) {
    Column({ space: 2 }) {
      Text(String(value))
        .fontSize(Tokens.cappedFontVp('pageTitle', 1, true))
        .fontFeature(Tokens.tabularNumerals)
        .fontWeight(FontWeight.Bold)
        .fontColor(ink)
        .maxLines(1)
      Text(label)
        .fontSize(Tokens.cappedFontVp('badge', 1, true))
        .fontWeight(FontWeight.Medium)
        .fontColor($r('app.color.persona_secondary'))
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
    }
    .layoutWeight(1)
    .constraintSize({ minHeight: 48 })
    .padding({ left: 10, right: 10, top: 8, bottom: 8 })
    .borderRadius(12)
    .backgroundColor(wash)
    .alignItems(HorizontalAlign.Start)
    .onClick(() => this.openAgents())
  }

  build() {
    Column({ space: 6 }) {
      Row({ space: 8 }) {
        Row({ space: 6 }) {
          Circle()
            .width(8)
            .height(8)
            .fill(this.needsYouCount > 0 ? $r('app.color.persona_needs_mark') : $r('app.color.persona_working_mark'))
          Text($r('app.string.widget_agents_title'))
            .fontSize(Tokens.cappedFontVp('caption', 1, false))
            .fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.persona_ink'))
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (this.demoMode) {
            Text($r('app.string.widget_demo_badge'))
              .fontSize(Tokens.cappedFontVp('badge', 1, true))
              .fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.persona_ai'))
              .maxLines(1)
              .padding({ left: 6, right: 6, top: 2, bottom: 2 })
              .borderRadius(999)
              .backgroundColor($r('app.color.persona_ai_wash'))
          }
        }
        .layoutWeight(1)
        .constraintSize({ minHeight: 44 })
        .alignItems(VerticalAlign.Center)
        .onClick(() => this.openAgents())

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.arrow_clockwise'))
            .fontSize('15vp')
            .fontColor([$r('app.color.persona_secondary')])
        }
        .width(44)
        .height(44)
        .backgroundColor($r('app.color.persona_control'))
        .accessibilityText($r('app.string.widget_refresh'))
        .onClick(() => this.triggerRefresh())
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      Row({ space: 8 }) {
        this.pulseTile(
          $r('app.string.widget_needs_you'),
          this.needsYouCount,
          $r('app.color.persona_needs'),
          $r('app.color.persona_needs_wash')
        )
        this.pulseTile(
          $r('app.string.widget_working'),
          this.workingCount,
          $r('app.color.persona_working'),
          $r('app.color.persona_working_wash')
        )
        this.pulseTile(
          $r('app.string.widget_agents_idle'),
          this.idleCount,
          $r('app.color.persona_secondary'),
          $r('app.color.persona_control')
        )
      }
      .width('100%')

      Row({ space: 6 }) {
        Circle()
          .width(7)
          .height(7)
          .fill(
            this.topAgentState === 'needs_you'
              ? $r('app.color.persona_needs_mark')
              : this.topAgentState === 'working'
                ? $r('app.color.persona_working_mark')
                : $r('app.color.persona_secondary')
          )
        Text(this.topAgentTitle ? this.topAgentTitle : $r('app.string.widget_agents_no_active'))
          .fontSize(Tokens.cappedFontVp('caption', 1, true))
          .fontWeight(FontWeight.Medium)
          .fontColor($r('app.color.persona_ink'))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
        SymbolGlyph($r('sys.symbol.arrow_up_right'))
          .fontSize('14vp')
          .fontColor([$r('app.color.persona_secondary')])
      }
      .width('100%')
      .constraintSize({ minHeight: 44 })
      .padding({ left: 10, right: 10 })
      .borderRadius(12)
      .backgroundColor($r('app.color.persona_grouped'))
      .alignItems(VerticalAlign.Center)
      .onClick(() => this.openTopAgent())
    }
    .width('100%')
    .height('100%')
    .padding(12)
    .backgroundColor($r('app.color.persona_surface'))
    .borderRadius(20)
    .border({ width: 0.5, color: $r('app.color.persona_hairline_glass'), radius: 20 })
  }
}
