import { bundleManager, common } from '@kit.AbilityKit';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { HubProfile } from '../models/Wire';
import { workoutAccess, requestWorkoutAccess, WorkoutAccessResult } from '../platform/PhoneWorkoutAccess';
import { nativeHealthSync } from '../platform/NativeHealthSync';
import { screenScrollPreference, ScreenScrollPreference } from '../platform/ScreenScrollPreference';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { screenScrollChoices } from '../core/ScreenWheel';
import {
  buildLocalStorageSegments,
  formatLocalStorageBytes
} from '../core/LocalStorageBuckets';
import type {
  LocalStorageBarSegment,
  LocalStorageBucketRow,
  LocalStorageKind,
  LocalStorageSummary
} from '../core/LocalStorageBuckets';
import {
  clearAllLocalStorageCaches,
  clearLocalStorageBucket,
  scanLocalStorage
} from '../platform/LocalStorageScanner';
import { Haptics } from '../platform/Haptics';
import { ResourceRow } from '../models/Wire';
import { BlockedCodexDirsSheet } from './BlockedCodexDirsSheet';
import { LicenseNotices } from './LicenseNotices';
import { PostPairingNetworkSheet } from './PostPairingNetworkSheet';

@ComponentV2
export struct PhoneSettingsDevicePages {
  @Require @Param model:ClientModel;
  @Require @Param page:string;
  @Param elevated:boolean=false;
  @Event onOpen:(page:string)=>void=()=>{};
  @Event onPair:()=>void=()=>{};
  @Local private env:NativeEnvironment=nativeEnvironment;
  @Local version:string='';
  @Local buildNumber:string='';
  @Local localStorage:LocalStorageSummary | undefined=undefined;
  @Local clearingBucket:string='';
  @Local storageError:boolean=false;
  @Local licenses:boolean=false;
  @Local postPairingOpen:boolean=false;
  @Local postPairingTab:'addresses' | 'cf_access' | 'connect_qr'='addresses';
  @Local renamingHub:string='';
  @Local hubDraft:string='';
  @Local hubSaving:boolean=false;
  @Local screenScroll:ScreenScrollPreference=screenScrollPreference;
  private active:boolean=false;
  private healthRevision:number=0;
  @Local workoutState:string='';
  @Local workoutCode:number=0;
  @Local autoWorkoutReports:boolean=false;
  @Local workoutReportsSaving:boolean=false;
  @Local private codexDirsSheetOpen:boolean=false;
  @Local private codexDirsMachineId:string='';
  @Local private codexDirsMachineName:string='';

  private openMachineCodexDirs(row?: ResourceRow): void {
    const picked = row || this.model.machines.find((m: ResourceRow) => (m.machine || m.id) === this.model.mainMachineId) || this.model.machines[0];
    const mid = (picked?.machine || picked?.id || this.model.mainMachineId || '').trim();
    if (!mid) return;
    Haptics.tap();
    this.codexDirsMachineId = mid;
    this.codexDirsMachineName = picked?.title || mid;
    this.codexDirsSheetOpen = true;
  }
  aboutToAppear():void { this.active=true;this.load().catch(() => {}); }
  aboutToDisappear():void {
    this.active=false;this.healthRevision++;
    this.codexDirsSheetOpen=false;this.codexDirsMachineId='';this.codexDirsMachineName='';
  }
  @Monitor('page') changed():void { this.load().catch(() => {}); }
  @Monitor('page','model.profile') resetCodexDirsSheet():void {
    this.codexDirsSheetOpen=false;this.codexDirsMachineId='';this.codexDirsMachineName='';
  }
  private hostContext():common.Context | undefined {
    try { return this.getUIContext().getHostContext(); }
    catch (_) { return undefined; }
  }
  private async load():Promise<void> {
    const healthRevision=++this.healthRevision;
    if (this.page==='phone_health_reports') {
      this.workoutState='';this.workoutCode=0;
      const scope = this.model && typeof this.model.scope === 'function' ? (this.model.scope() || 'default') : 'default';
      let enabled = false;
      try { enabled = await nativeHealthSync.isAutoWorkoutReportsEnabled(this.hostContext(), scope); }
      catch (_) { enabled = false; }
      let answer:WorkoutAccessResult=new WorkoutAccessResult('unknown');
      try {
        answer=await workoutAccess(this.hostContext());
      } catch (_) {
        answer=new WorkoutAccessResult('unknown');
      }
      if (this.active && this.page==='phone_health_reports' && healthRevision===this.healthRevision) {
        this.autoWorkoutReports=enabled;
        this.workoutState=answer.state;this.workoutCode=answer.code;
      }
    }
    if (this.page==='phone_live_screen') this.screenScroll.load(this.hostContext());
    if (this.page==='about') {
      try {
        const info=bundleManager.getBundleInfoForSelfSync(bundleManager.BundleFlag.GET_BUNDLE_INFO_DEFAULT);
        this.version=info.versionName;this.buildNumber=String(info.versionCode);
      } catch (_) { this.version='';this.buildNumber=''; }
    }
    if (this.page==='storage') {
      this.storageError=false;
      try {
        const summary=await scanLocalStorage(this.hostContext());
        if (this.active && this.page==='storage') { this.localStorage=summary; }
      } catch (_) { if (this.active && this.page==='storage') this.storageError=true; }
    }
  }
  private bytes(value:number):string { return formatLocalStorageBytes(value); }
  private bucketColor(kind:LocalStorageKind):ResourceColor {
    switch (kind) {
      case 'agentChats': return Colors.link;
      case 'chatImages': return Colors.ai;
      case 'feishuMedia': return Colors.teal;
      case 'pageState': return Colors.working;
      case 'web': return Colors.healthRose;
      case 'network': return Colors.indigo;
      case 'other': return Colors.tertiary;
      default: return Colors.secondary;
    }
  }
  private bucketIcon(kind:LocalStorageKind):Resource {
    switch (kind) {
      case 'agentChats': return Symbols.persona;
      case 'chatImages': return $r('sys.symbol.picture');
      case 'feishuMedia': return $r('sys.symbol.paperclip');
      case 'pageState': return Symbols.spaces;
      case 'web': return $r('sys.symbol.globe_badge_heart');
      case 'network': return $r('sys.symbol.icloud');
      case 'other': return Symbols.folder;
      default: return Symbols.gear;
    }
  }
  private confirmClearBucket(row:LocalStorageBucketRow):void {
    if (!row.meta.clearable || row.bytes<=0 || this.clearingBucket) return;
    this.getUIContext().showAlertDialog({
      title:tr('local_storage_clear_one_title').replace('{title}',tr(row.meta.titleKey)).replace('{size}',formatLocalStorageBytes(row.bytes)),
      message:tr(row.meta.clearEffectKey),
      primaryButton:{value:tr('cancel'),action:():void=>{}},
      secondaryButton:{value:tr('local_storage_clear_action'),action:():void=>{ void this.runClearBucket(row.meta.kind); }}
    });
  }
  private async runClearBucket(kind:LocalStorageKind):Promise<void> {
    if (this.clearingBucket) return;
    this.clearingBucket=kind;
    try {
      await clearLocalStorageBucket(this.hostContext(),kind);
      Haptics.tap();
      await this.load();
    } catch (_) {
      if (this.active) this.getUIContext().getPromptAction().showToast({message:tr('cache_unavailable')});
    } finally {
      if (this.active) this.clearingBucket='';
    }
  }
  private confirmClearAllCaches():void {
    const clearable=this.localStorage?.clearableBytes || 0;
    if (clearable<=0 || this.clearingBucket) return;
    this.getUIContext().showAlertDialog({
      title:tr('local_storage_clear_all_title').replace('{size}',formatLocalStorageBytes(clearable)),
      message:tr('local_storage_clear_all_body'),
      primaryButton:{value:tr('cancel'),action:():void=>{}},
      secondaryButton:{value:tr('local_storage_clear_action'),action:():void=>{ void this.runClearAllCaches(); }}
    });
  }
  private async runClearAllCaches():Promise<void> {
    if (this.clearingBucket) return;
    this.clearingBucket='all';
    try {
      await clearAllLocalStorageCaches(this.hostContext());
      Haptics.tap();
      await this.load();
    } catch (_) {
      if (this.active) this.getUIContext().getPromptAction().showToast({message:tr('cache_unavailable')});
    } finally {
      if (this.active) this.clearingBucket='';
    }
  }
  @Builder localStorageView() {
    Column({space:Tokens.spaceM}) {
      Column({space:Tokens.spaceS}) {
        Row({space:Tokens.spaceS}) {
          Text(this.localStorage ? formatLocalStorageBytes(this.localStorage.totalBytes) : tr('local_storage_calculating'))
            .fontSize(Tokens.typeSize('display', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('display'))
            .maxFontScale(Tokens.typeMaxScale('display'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .layoutWeight(1)
            .id('settings.storage.total')
          if (this.localStorage) {
            Text(tr('local_storage_including_caches').replace('{size}',formatLocalStorageBytes(this.localStorage.clearableBytes)))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
          }
        }.width('100%')

        Row({space:2}) {
          if (this.localStorage && buildLocalStorageSegments(this.localStorage).length>0) {
            ForEach(buildLocalStorageSegments(this.localStorage),(seg:LocalStorageBarSegment)=>{
              Blank()
                .height(10)
                .layoutWeight(seg.weight)
                .backgroundColor(this.bucketColor(seg.kind))
                .borderRadius(3)
            },(seg:LocalStorageBarSegment)=>seg.kind+':'+String(seg.bytes)+':'+String(seg.weight))
          } else {
            Blank().height(10).layoutWeight(1).backgroundColor(Colors.control).borderRadius(3)
          }
        }
        .width('100%')
        .height(10)
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusBadge)
        .clip(true)
        .id('settings.storage.bar')

        Text(tr('local_storage_footer'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }
      .width('100%')
      .padding({left:20,right:20,top:16,bottom:12})

      Divider().strokeWidth(Tokens.divider).color(Colors.divider)

      if (this.localStorage) {
        ForEach(this.localStorage.buckets,(row:LocalStorageBucketRow,idx:number)=>{
          if (idx>0) Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({left:60})
          Button({type:ButtonType.Normal}) {
            Row({space:12}) {
              Stack({alignContent:Alignment.Center}) {
                SymbolGlyph(this.bucketIcon(row.meta.kind)).fontSize('16vp').fontColor([Colors.onAction])
              }
              .width(32).height(32).borderRadius(Tokens.radiusBadge)
              .backgroundColor(this.bucketColor(row.meta.kind))
              .flexShrink(0)
              Column({space:2}) {
                Text(tr(row.meta.titleKey))
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .maxLines(1)
                Text(tr(row.meta.detailKey))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontColor(Colors.secondary)
                  .maxLines(2)
              }.layoutWeight(1).alignItems(HorizontalAlign.Start)
              if (this.clearingBucket===row.meta.kind) {
                LoadingProgress().width(20).height(20).color(Colors.link)
              } else {
                Text(formatLocalStorageBytes(row.bytes))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(row.meta.clearable && row.bytes>0 ? Colors.link : Colors.secondary)
              }
            }
            .width('100%')
            .constraintSize({minHeight:56})
            .padding({left:20,right:20,top:8,bottom:8})
          }
          .width('100%').padding(0).backgroundColor(Color.Transparent)
          .enabled(row.meta.clearable && row.bytes>0 && !this.clearingBucket)
          .id('settings.storage.bucket.'+row.meta.kind)
          .onClick(():void=>{ Haptics.tap(); this.confirmClearBucket(row); })
        },(row:LocalStorageBucketRow)=>row.meta.kind+':'+String(row.bytes)+':'+this.clearingBucket)

        Divider().strokeWidth(Tokens.divider).color(Colors.divider)
        Button(this.clearingBucket==='all' ? tr('local_storage_clearing') : tr('local_storage_clear_all'),
          {type:ButtonType.Normal,buttonStyle:ButtonStyleMode.TEXTUAL})
          .width('100%').constraintSize({minHeight:Tokens.touch})
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .fontColor(Colors.danger)
          .enabled(this.localStorage.clearableBytes>0 && !this.clearingBucket)
          .id('settings.storage.clear_all')
          .onClick(():void=>{ Haptics.tap(); this.confirmClearAllCaches(); })
      }
      if (this.storageError) this.action(tr('retry'),'settings.storage.retry',()=>{this.load().catch(() => {});})
    }.width('100%')
  }
  @Builder info(label:string,value:string) {
    Row({space:10}) {
      Text(label)
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontColor(Colors.ink).layoutWeight(1)
      Text(value)
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontFeature(Tokens.tabularNumerals)
        .fontColor(Colors.secondary)
    }.width('100%').constraintSize({minHeight:48}).padding({left:20,right:20,top:6,bottom:6}).accessibilityGroup(true)
  }
  @Builder action(label:string,id:string,tap:()=>void) {
    Button(label,{type:ButtonType.Normal,buttonStyle:ButtonStyleMode.TEXTUAL})
      .width('100%').constraintSize({minHeight:48})
      .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('buttonPrimary'))
      .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
      .fontColor(Colors.link).onClick(tap).id(id)
  }
  @Builder notices() { LicenseNotices() }
  @Builder hubMenu(profile:HubProfile) {
    Menu() {
      MenuItem({content:tr('rename')}).onClick(()=>{ this.hubDraft=this.model.workspaceName(profile); this.renamingHub=profile.id; }).id('settings.hub.rename')
    }
  }
  private async saveHubName(profile:HubProfile):Promise<void> {
    if (this.hubSaving || this.renamingHub!==profile.id) return;
    this.hubSaving=true;
    try { await this.model.renameWorkspace(profile,this.hubDraft); if (this.renamingHub===profile.id) this.renamingHub=''; }
    catch (_) { if (this.active) this.getUIContext().getPromptAction().showToast({message:tr('cache_unavailable')}); }
    finally { this.hubSaving=false; }
  }
  @Builder hubRename(profile:HubProfile) {
    Column({space:8}) {
      TextInput({text:this.hubDraft,placeholder:profile.name || profile.hubId}).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).onChange((name:string)=>this.hubDraft=name)
        .accessibilityText(tr('workspace_local_name')).onSubmit(()=>this.saveHubName(profile)).enabled(!this.hubSaving).id('settings.hub.rename.input')
      Text(tr('workspace_local_name')).fontSize(Tokens.caption).minFontScale(Tokens.typeMinScaleFor(Tokens.caption)).maxFontScale(Tokens.interfaceScaleFor(Tokens.caption)).fontColor(Colors.secondary)
      Row({space:8}) {
        Button(tr('cancel'),{buttonStyle:ButtonStyleMode.TEXTUAL}).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.link).enabled(!this.hubSaving).onClick(()=>this.renamingHub='')
        Button(tr('save'),{buttonStyle:ButtonStyleMode.TEXTUAL}).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).fontColor(Colors.link).enabled(!this.hubSaving).onClick(()=>this.saveHubName(profile)).id('settings.hub.rename.save')
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding({left:20,right:20,top:4,bottom:8})
  }
  private async toggleAutoWorkoutReports(enabled: boolean): Promise<void> {
    if (this.workoutReportsSaving) return;
    this.workoutReportsSaving = true;
    const context = this.hostContext();
    const scope = this.model && typeof this.model.scope === 'function' ? (this.model.scope() || 'default') : 'default';
    try {
      if (enabled) {
        if (!context) {
          if (this.active) this.autoWorkoutReports = false;
          return;
        }
        const requested = await requestWorkoutAccess(context as common.UIAbilityContext);
        if (this.active) {
          this.workoutState = requested.state;
          this.workoutCode = requested.code;
        }
        if (requested.state !== 'granted') {
          await nativeHealthSync.setAutoWorkoutReportsEnabled(context, scope, false);
          if (this.active) {
            this.autoWorkoutReports = false;
            this.getUIContext().getPromptAction().showToast({ message: tr('phone_workout_not_granted') });
          }
          return;
        }
      }
      const saved = await nativeHealthSync.setAutoWorkoutReportsEnabled(context, scope, enabled);
      if (this.active) {
        if (saved) this.autoWorkoutReports = enabled;
        else this.getUIContext().getPromptAction().showToast({ message: tr('cache_unavailable') });
      }
    } finally {
      this.workoutReportsSaving = false;
    }
  }
  build() {
    List() {
      ListItem() { Column() {
        if (this.page==='about') {
          this.info(tr('version'),this.version || tr('unknown'))
          this.info(tr('phone_settings_build'),this.buildNumber || tr('unknown'))
          this.action(tr('diagnostics'),'settings.about.diagnostics',()=>this.onOpen('diagnostics'))
          this.action(tr('open_source_licenses'),'settings.about.licenses',()=>{this.licenses=true;})
        } else if (this.page==='phone_health_reports') {
          Row({ space: 10 }) {
            Column({ space: 2 }) {
              Text(tr('phone_auto_workout_reports'))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontColor(Colors.ink)
              Text(tr(this.autoWorkoutReports ? 'workout_reports_enabled_hint' : 'workout_reports_disabled_hint'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }.layoutWeight(1).alignItems(HorizontalAlign.Start)
            Toggle({ type: ToggleType.Switch, isOn: this.autoWorkoutReports })
              .selectedColor(Colors.action)
              .enabled(!this.workoutReportsSaving && this.workoutState !== 'unavailable')
              .onChange((isOn: boolean) => {
                if (isOn !== this.autoWorkoutReports) {
                  this.toggleAutoWorkoutReports(isOn).catch(() => {});
                }
              })
              .id('settings.health.auto_workout_reports.toggle')
          }.width('100%').constraintSize({ minHeight: 52 }).padding({ left: 20, right: 20, top: 8, bottom: 8 }).alignItems(VerticalAlign.Center)
          Column() {
          if (!this.workoutState) LoadingProgress().height(28).width(28)
          else if (this.workoutState==='granted' || this.workoutState==='not_granted') {
            this.info(tr('phone_workout_access'),tr('phone_workout_'+this.workoutState))
          } else { Text(tr('phone_workout_'+this.workoutState)+(this.workoutCode ? ' ('+this.workoutCode+')':''))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary).width('100%').padding(16) }
          }.width('100%').id('settings.health.access.'+(this.workoutState || 'checking'))
          Text(tr('phone_workout_access_note'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).padding(16)
          this.action(tr('phone_workout_check'),'settings.health.check',()=>{this.load().catch(() => {});})
        } else if (this.page==='phone_live_screen') {
          Text(tr('phone_screen_scroll_speed'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.secondary).padding(12)
          ForEach(screenScrollChoices,(choice:string)=>{
            Button({type:ButtonType.Normal}) { Row({space:8}) {
              Text(tr('phone_screen_'+choice))
                .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('cardTitle'))
                .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                .fontColor(Colors.ink).layoutWeight(1)
              if (this.screenScroll.choice===choice) SymbolGlyph($r('sys.symbol.checkmark')).fontSize('17vp').fontColor([Colors.link])
            }.width('100%').padding({left:20,right:20}) }.width('100%').constraintSize({minHeight:48}).backgroundColor(Color.Transparent)
              .accessibilitySelected(this.screenScroll.choice===choice).enabled(this.screenScroll.ready && !this.screenScroll.saving)
              .onClick(()=>{this.screenScroll.choose(choice).then((saved:boolean)=>{if(this.active && !saved)this.getUIContext().getPromptAction().showToast({message:tr('cache_unavailable')});});})
              .id('settings.live_screen.speed.'+choice)
          },(choice:string)=>choice)
          Text(tr('phone_screen_scroll_hint'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).padding(16)
        } else if (this.page==='storage') {
          this.localStorageView()
        } else if (this.page==='phone_hubs') {
          ForEach(this.model.profiles,(profile:HubProfile)=>{
            Button({type:ButtonType.Normal}) {
              this.info(this.model.workspaceName(profile),tr(this.model.workspaceStatus(profile)))
            }.padding(0).width('100%').backgroundColor(Color.Transparent).accessibilitySelected(profile.id===this.model.profile.id)
              .onClick(()=>{ if (profile.id!==this.model.profile.id) this.model.selectProfile(profile).catch((err:Error)=>this.model.reportError(err)); })
              .bindContextMenu(this.hubMenu(profile),ResponseType.LongPress).id('settings.hub.'+profile.id)
            if (this.model.workspaceStatus(profile)==='workspace_pair_again') this.action(tr('workspace_pair_action'),'settings.hub.repair.'+profile.id,()=>this.onPair())
            if (this.renamingHub===profile.id) this.hubRename(profile)
          },(profile:HubProfile)=>profile.id)
          this.action(tr('net_pair_title'),'settings.hub.network_qr',()=>{ this.postPairingTab='addresses'; this.postPairingOpen=true; })
          this.action(tr('ssh_settings'),'settings.hub.ssh',()=>this.onOpen('ssh'))
          this.action(tr('diagnostics'),'settings.hub.diagnostics',()=>this.onOpen('diagnostics'))
          if (this.model.machines.length > 0) this.action(tr('codex_dirs_manage'),'settings.hub.codex_dirs',()=>this.openMachineCodexDirs())
          this.action(tr('connect'),'settings.hub.add',()=>this.onPair())
        } else if (this.page==='phone_pairing') {
          if (this.model.profile.id && !this.model.demo) {
            this.action(tr('net_pair_qr_header'),'settings.pairing.connect_qr',()=>{ this.postPairingTab='connect_qr'; this.postPairingOpen=true; })
          }
          this.action(tr('connect'),'settings.pairing.connect',()=>this.onPair())
          if (this.model.profile.id && !this.model.demo) {
            this.action(tr('phone_machines'),'settings.pairing.machines',()=>this.onOpen('machines'))
            if (this.model.machines.length > 0) this.action(tr('codex_dirs_manage'),'settings.pairing.codex_dirs',()=>this.openMachineCodexDirs())
            this.action(tr('devices'),'settings.pairing.devices',()=>this.onOpen('devices'))
          }
        }
      }.width('100%').backgroundColor(Colors.card(this.elevated)).borderRadius(PhoneStyle.cardRadius).clip(true) }
      ListItem() {
        Row().width(0).height(0)
          .bindSheet($$this.postPairingOpen, this.postPairingBuilder(), {
            height: SheetSize.LARGE,
            showClose: false,
            backgroundColor: Colors.sheetBackground
          })
      }
      ListItem() {
        Column().width(0).height(0)
          .bindSheet($$this.codexDirsSheetOpen, this.codexDirsBuilder(), {
            height: SheetSize.LARGE,
            showClose: false,
            dragBar: true,
            backgroundColor: Colors.sheetBackground,
            onDisappear: () => { this.codexDirsSheetOpen = false; }
          })
      }
    }.width('100%').height('100%').padding({left:16,right:16,top:28,bottom:24}).backgroundColor(Colors.listGroup(this.elevated))
      .bindSheet($$this.licenses,this.notices(),{title:{title:tr('open_source_licenses')},height:SheetSize.LARGE,showClose:true})
  }

  @Builder codexDirsBuilder() {
    BlockedCodexDirsSheet({
      model: this.model,
      machineId: this.codexDirsMachineId || this.model.mainMachineId,
      machineLabel: this.codexDirsMachineName,
      canEdit: !this.model.demo,
      onClose: () => { this.codexDirsSheetOpen = false; }
    })
  }

  @Builder postPairingBuilder() {
    PostPairingNetworkSheet({
      model: this.model,
      initialTab: this.postPairingTab,
      onClose: () => { this.postPairingOpen = false; }
    })
  }
}
