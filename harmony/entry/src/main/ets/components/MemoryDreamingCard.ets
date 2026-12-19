import { ClientModel } from '../models/ClientModel';
import { ResourceRow, Wire } from '../models/Wire';
import { HttpFailure } from '../platform/HubTransport';
import { Colors } from '../design/Colors';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct MemoryDreamingCard {
  @Param dreamingEnabled: boolean = false;
  @Param saving: boolean = false;
  @Param canWrite: boolean = true;
  @Param errorMessage: string = '';
  @Event onToggle: (next: boolean) => void = (_next: boolean) => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  build() {
    Column({ space: Tokens.gap }) {
      Column({ space: Tokens.gap }) {
        Row({ space: Tokens.inset }) {
          SymbolGlyph($r('sys.symbol.wand_and_stars'))
            .fontSize('20vp')
            .fontColor([Colors.ai])
            .accessibilityLevel('no')
          Text(tr('memory_dreaming_title'))
            .layoutWeight(1)
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          PersonaStatusPill({
            tone: this.saving ? 'working' : this.dreamingEnabled ? 'ai' : 'neutral',
            label: tr(this.saving ? 'memory_dreaming_status_saving' : this.dreamingEnabled ? 'memory_dreaming_status_on' : 'memory_dreaming_status_off'),
            identity: 'assistant.memory.dreaming.status'
          })
          Toggle({ type: ToggleType.Switch, isOn: this.dreamingEnabled })
            .selectedColor(Colors.positive)
            .enabled(this.canWrite && !this.saving)
            .accessibilityText(tr('memory_dreaming_title'))
            .onChange((value: boolean) => {
              if (value !== this.dreamingEnabled) {
                Haptics.selection();
                this.onToggle(value);
              }
            })
            .id('assistant.memory.dreaming')
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.touch })

        Text(tr('memory_dreaming_hint'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .fontColor(Colors.secondary)
          .width('100%')

        if (this.errorMessage) {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph($r('sys.symbol.exclamationmark_circle'))
              .fontSize('15vp')
              .fontColor([Colors.danger])
              .accessibilityLevel('no')
            Text(this.errorMessage)
              .layoutWeight(1)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.danger)
          }
          .width('100%')
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
          .backgroundColor(Colors.dangerWash)
          .borderRadius(Tokens.radiusControl)
          .id('assistant.memory.dreaming.error')
        }
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
      .shadow(PhoneStyle.cardElevation(this.env.dark))

      Text(tr('memory_dreaming_footer'))
        .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
        .fontColor(Colors.secondary)
        .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs })
        .width('100%')
        .id('assistant.memory.dreaming.footer')
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
  }
}

// The owner's lesson list is not a receipt for a particular leader snapshot.

@ComponentV2
export struct ProjectMemoryCard {
  @Require @Param model: ClientModel;
  @Require @Param project: ResourceRow;
  @Local private lessons: Record<string, Object>[] = [];
  @Local private lessonsEnabled: boolean = false;
  @Local private state: string = '';
  @Local private expanded: boolean = false;
  private seq: number = 0;
  private alive: boolean = false;
  aboutToAppear(): void { this.alive = true; this.reload(); }
  aboutToDisappear(): void { this.alive = false; this.seq++; }
  @Monitor('model', 'model.profile', 'model.connected', 'project')
  reload(): void {
    this.seq++; this.lessons = []; this.lessonsEnabled = false; this.state = ''; this.expanded = false;
    if (this.alive && this.model.connected && !this.model.demo && this.project.path === 'projects') void this.load();
  }
  private async load(): Promise<void> {
    const seq = ++this.seq, root = this.model, project = this.project;
    const generation = root.connectionGeneration(), scope = root.scope(), target = project.key();
    const current = (): boolean => this.alive && seq === this.seq && root === this.model && root.owns(generation, scope) &&
      root.connected && this.project.key() === target;
    this.state = 'loading';
    try {
      const owner = await root.viewFor(project);
      if (!current()) return;
      const epoch = owner.connectionGeneration(), ownerScope = owner.scope();
      const admit = (): boolean => current() && owner.connected && owner.owns(epoch, ownerScope) && root.directoryOwners().includes(owner);
      if (!admit()) { this.state = 'failed'; return; }
      const raw = await owner.repo().call('/api/v1/kb/projects/' + encodeURIComponent(project.id) + '/lessons', 'GET', {}, '', admit);
      if (!admit()) { if (current()) this.state = 'failed'; return; }
      const rows = Wire.rows(raw, 'lessons');
      if (!Array.isArray(raw['lessons']) || typeof raw['enabled'] !== 'boolean' ||
          rows.some((lesson: Record<string, Object>) => !Wire.text(lesson, 'id') || !Wire.text(lesson, 'text'))) { this.state = 'failed'; return; }
      this.lessons = rows; this.lessonsEnabled = Wire.bool(raw, 'enabled'); this.state = 'ready';
    } catch (e) {
      if (current()) this.state = e instanceof HttpFailure && [403,404,405].includes(e.status) ? '' : 'failed';
    }
  }

  build() {
    Column({ space: Tokens.gap }) {
      if (this.state === 'failed') {
        Button(tr('w44c_retry_memory')).constraintSize({ minHeight: Tokens.touch })
          .fontSize(Tokens.typeSize('buttonSecondary', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .accessibilityText(tr('w44c_retry_memory')).onClick(() => { void this.load(); })
      } else if (this.lessons.length) {
        Button(tr('w44c_memory_context_title').replace('{count}', String(this.lessons.length)), { buttonStyle: ButtonStyleMode.TEXTUAL })
          .constraintSize({ minHeight: Tokens.touch }).fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .accessibilityText(tr('w44c_memory_context_title').replace('{count}', String(this.lessons.length)))
          .accessibilitySelected(this.expanded).onClick(() => { this.expanded = !this.expanded; })
        if (this.expanded) {
          Text(tr(this.lessonsEnabled ? 'w44c_leader_context_note' : 'w44c_lessons_off'))
            .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary)
          ForEach(this.lessons, (lesson: Record<string, Object>) => {
            Column({ space: Tokens.spaceXs }) {
              Text(Wire.text(lesson, 'text')).fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.ink)
              if (Wire.bool(lesson, 'stale')) {
                PersonaStatusPill({ tone: 'neutral', label: tr('w44c_older_lesson') })
              }
            }.width('100%').alignItems(HorizontalAlign.Start)
          }, (lesson: Record<string, Object>): string => Wire.text(lesson, 'id') + ':' + Wire.text(lesson, 'last_seen_at') +
            ':' + String(Wire.bool(lesson, 'stale')) + ':' + Wire.text(lesson, 'text'))
        }
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}
