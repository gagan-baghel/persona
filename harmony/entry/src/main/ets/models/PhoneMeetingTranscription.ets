import type { ClientModel } from './ClientModel';
import type { HubRepository } from './HubRepository';
import { Wire } from './Wire';
import type { HarmonySpeechSetupOffer } from '../core/SpeechSetup';
import {
  buildSpeechSetupPostBody,
  parseSpeechSetup,
  SPEECH_SETUP_PATH,
  SPEECH_SETUP_TIMEOUT_MS,
  SpeechSetupFailure,
  speechSetupAcceptLanguageHeader,
  speechSetupNeedOffer,
  speechSetupPostPath
} from '../core/SpeechSetup';
import {
  DEFAULT_MEETING_LIMIT_MINUTES,
  DEFAULT_MEETING_QUIET_MINUTES,
  isValidMeetingLimitMinutes,
  isValidMeetingQuietMinutes
} from '../core/SupervisionFleet';

type Fields=Record<string,Object>;
export class MeetingSpeechService {
  ref:string;name:string;contribution:string;
  constructor(ref:string,name:string,contribution:string) { this.ref=ref;this.name=name;this.contribution=contribution; }
}

export function meetingGlossary(lines:string[]):string[]|undefined {
  const seen=new Set<string>(), clean:string[]=[];
  for (const raw of lines) {
    const term=raw.trim().replace(/\s+/g,' '), key=term.toLowerCase();
    if (!term || seen.has(key)) continue;
    if (Array.from(term).length>40 || clean.length>=200) return undefined;
    seen.add(key);clean.push(term);
  }
  return clean;
}

export function meetingSpeechServices(rows:Fields[]):MeetingSpeechService[] {
  const choices=[new MeetingSpeechService('','','')], seen=new Set<string>();
  for (const r of rows) {
    const id=Wire.text(r,'id'), name=Wire.text(r,'name') || id;
    if (!id) continue;
    if (id==='voice') { choices[0].name=name; continue; }
    for (const item of Wire.strings(Wire.object(r,'contributes'),'transcription')) {
      const ref=id+'/'+item;
      if (item && !seen.has(ref)) { seen.add(ref); choices.push(new MeetingSpeechService(ref,name,item)); }
    }
  }
  return choices;
}

@ObservedV2
export class PhoneMeetingTranscription {
  @Trace offered:boolean=false;
  @Trace ready:boolean=false;
  @Trace retentionDays:number=0;
  @Trace mode:string='device';
  @Trace glossary:string[]=[];
  @Trace extensionRef:string='';
  @Trace choices:MeetingSpeechService[]=[];
  @Trace saving:boolean=false;
  @Trace error:string='';
  @Trace guardOffered:boolean=false;
  @Trace quietMinutes:number=DEFAULT_MEETING_QUIET_MINUTES;
  @Trace limitMinutes:number=DEFAULT_MEETING_LIMIT_MINUTES;
  @Trace quietAutoEnd:boolean=false;
  @Trace guardSaving:boolean=false;
  @Trace guardError:string='';
  @Trace setupOffer:HarmonySpeechSetupOffer|undefined=undefined;
  private owner:ClientModel|undefined;
  private repo:HubRepository|undefined;
  private generation:number=0;
  private scope:string='';
  private revision:number=0;
  close():void {
    this.revision++;this.offered=false;this.ready=false;this.retentionDays=0;this.mode='device';this.glossary=[];this.extensionRef='';this.choices=[];
    this.saving=false;this.error='';
    this.guardOffered=false;this.quietMinutes=DEFAULT_MEETING_QUIET_MINUTES;this.limitMinutes=DEFAULT_MEETING_LIMIT_MINUTES;this.quietAutoEnd=false;this.guardSaving=false;this.guardError='';
    this.setupOffer=undefined;
    this.owner=undefined;this.repo=undefined;
  }
  private current(n:number):boolean {
    const owner=this.owner;
    return !!owner && n===this.revision && owner.connected && owner.owns(this.generation,this.scope) && owner.repo()===this.repo;
  }
  private apply(data:Fields):void {
    const sameManager=Wire.text(data,'manager',this.owner?.profile.manager || '')===(this.owner?.profile.manager || '');
    const days=Wire.number(data,'recording_days');
    this.retentionDays=sameManager && Number.isInteger(days) && days>=1 && days<=365 ? days : 0;
    const mode=Wire.text(data,'meeting_transcription_default');
    this.offered=sameManager && ['device','hub'].includes(mode);this.mode=this.offered ? mode : 'device';this.ready=Wire.bool(data,'meeting_transcription_ready');
    this.glossary=Wire.strings(data,'meeting_glossary');this.extensionRef=Wire.text(data,'meeting_transcription_extension');
    const quiet=data['meeting_quiet_minutes'], limit=data['meeting_limit_minutes'];
    this.guardOffered=sameManager && typeof quiet==='number' && typeof limit==='number';
    if (this.guardOffered) {
      this.quietMinutes=isValidMeetingQuietMinutes(quiet as number) ? (quiet as number) : DEFAULT_MEETING_QUIET_MINUTES;
      this.limitMinutes=isValidMeetingLimitMinutes(limit as number) ? (limit as number) : DEFAULT_MEETING_LIMIT_MINUTES;
      this.quietAutoEnd=Wire.bool(data,'meeting_quiet_auto_end');
    } else {
      this.quietMinutes=DEFAULT_MEETING_QUIET_MINUTES;
      this.limitMinutes=DEFAULT_MEETING_LIMIT_MINUTES;
      this.quietAutoEnd=false;
    }
  }
  async open(owner:ClientModel):Promise<void> {
    this.close();this.owner=owner;this.generation=owner.connectionGeneration();this.scope=owner.scope();
    if (!owner.connected) return;
    const n=this.revision,repo=owner.repo();this.repo=repo;
    try {
      const data=await repo.call('/api/v1/assistant');if (!this.current(n)) return;
      this.apply(data);
      if (this.offered) {
        const langHeaders = owner.language && owner.language !== 'default'
          ? speechSetupAcceptLanguageHeader(owner.language)
          : undefined;
        const setupPromise = owner.features.includes('extensions')
          ? repo.call(SPEECH_SETUP_PATH, 'GET', {}, '', () => this.current(n), false, undefined, false, undefined, langHeaders)
              .catch(() => ({} as Fields))
          : Promise.resolve({} as Fields);
        const plugins=await repo.call(owner.features.includes('extensions') ? '/api/v1/extensions' : '/api/v1/plugins');
        if (this.current(n)) this.choices=meetingSpeechServices(Wire.has(plugins,'extensions') ? Wire.rows(plugins,'extensions') : Wire.rows(plugins,'plugins'));
        const setupRaw = await setupPromise;
        if (this.current(n)) {
          const parsedSetup = parseSpeechSetup(setupRaw);
          this.setupOffer = parsedSetup ? speechSetupNeedOffer(parsedSetup.meetings) : undefined;
        }
      } else {
        this.setupOffer = undefined;
      }
    } catch (_) { if (this.current(n) && !this.offered) this.error='failed'; }
  }
  async setupMeetings(key: string = ''): Promise<void> {
    const repo = this.repo, owner = this.owner, n = this.revision;
    if (!repo || !owner || !this.current(n)) {
      throw new SpeechSetupFailure(0, 'failed');
    }
    const headers = owner.language && owner.language !== 'default'
      ? speechSetupAcceptLanguageHeader(owner.language)
      : undefined;
    const result = await repo.call(
      speechSetupPostPath('meetings'),
      'POST',
      buildSpeechSetupPostBody(key),
      '',
      () => this.current(n),
      false,
      undefined,
      false,
      undefined,
      headers,
      SPEECH_SETUP_TIMEOUT_MS
    );
    if (!this.current(n)) return;
    const parsed = parseSpeechSetup(result);
    if (parsed) {
      this.setupOffer = speechSetupNeedOffer(parsed.meetings);
    } else {
      this.setupOffer = undefined;
    }
    await this.open(owner);
  }
  serviceName():string {
    if (!this.extensionRef) return '';
    return this.choices.find((value:MeetingSpeechService) => value.ref===this.extensionRef)?.name || this.extensionRef.split('/')[0];
  }
  private previous(field:string):Object {
    if (field==='meeting_transcription_default') return this.mode;
    if (field==='meeting_glossary') return this.glossary;
    return this.extensionRef;
  }
  async choose(field:string,raw:Object):Promise<boolean> {
    const repo=this.repo,owner=this.owner,n=this.revision,path='/api/v1/assistant';
    if (!repo || !owner || this.saving || !this.offered || !this.current(n)) return false;
    let value:Object=raw;
    if (field==='meeting_glossary') {
      if (!Array.isArray(raw) || !(raw as Object[]).every((s:Object) => typeof s==='string')) return false;
      const clean=meetingGlossary(raw as string[]); if (!clean) { this.error='meeting_glossary_limit'; return false; } value=clean;
    } else if (field==='meeting_transcription_default') {
      if (typeof raw!=='string' || !['device','hub'].includes(raw as string)) return false;
    } else if (field==='meeting_transcription_extension') {
      if (typeof raw!=='string' || !this.choices.some((c:MeetingSpeechService) => c.ref===raw)) return false;
    } else return false;
    const expected=JSON.stringify(this.previous(field)), requested=JSON.stringify(value);
    if (expected===requested) return true;
    if (owner.operationBlocked(path)) { this.error='pending_action';return false; }
    this.saving=true;this.error='';
    try {
      const latest=await repo.call(path);if (!this.current(n)) return false;
      this.apply(latest);
      if (!this.offered || JSON.stringify(this.previous(field))!==expected) { this.error='request_updated';return false; }
      await repo.call(path,'PUT',Wire.payload([field],[value]),'',() => this.current(n));
      if (!this.current(n)) return false;
      const confirmed=await repo.call(path); if (!this.current(n)) return false;
      this.apply(confirmed);if (!this.offered || JSON.stringify(this.previous(field))!==requested) { this.error='request_updated';return false; }
      return true;
    } catch (error) {
      if (this.current(n)) this.error=Wire.bool(error as Object as Fields,'resultUnknown') ? 'result_unknown' : 'failed';
      return false;
    } finally { if (this.revision===n) this.saving=false; }
  }
  private previousGuard(field:string):Object {
    if (field==='meeting_quiet_minutes') return this.quietMinutes;
    if (field==='meeting_limit_minutes') return this.limitMinutes;
    return this.quietAutoEnd;
  }
  async chooseGuard(field:string,raw:Object):Promise<boolean> {
    const repo=this.repo,owner=this.owner,n=this.revision,path='/api/v1/assistant';
    if (!repo || !owner || this.guardSaving || !this.guardOffered || !this.current(n)) return false;
    if (field==='meeting_quiet_minutes') {
      if (typeof raw!=='number' || !isValidMeetingQuietMinutes(raw as number)) { this.guardError='bad_meeting_guard'; return false; }
    } else if (field==='meeting_limit_minutes') {
      if (typeof raw!=='number' || !isValidMeetingLimitMinutes(raw as number)) { this.guardError='bad_meeting_guard'; return false; }
    } else if (field==='meeting_quiet_auto_end') {
      if (typeof raw!=='boolean') return false;
    } else return false;
    const expected=JSON.stringify(this.previousGuard(field)), requested=JSON.stringify(raw);
    if (expected===requested) return true;
    if (owner.operationBlocked(path)) { this.guardError='pending_action';return false; }
    this.guardSaving=true;this.guardError='';
    try {
      const latest=await repo.call(path);if (!this.current(n)) return false;
      this.apply(latest);
      if (!this.guardOffered || JSON.stringify(this.previousGuard(field))!==expected) { this.guardError='request_updated';return false; }
      await repo.call(path,'PUT',Wire.payload([field],[raw]),'',() => this.current(n));
      if (!this.current(n)) return false;
      const confirmed=await repo.call(path); if (!this.current(n)) return false;
      this.apply(confirmed);if (!this.guardOffered || JSON.stringify(this.previousGuard(field))!==requested) { this.guardError='request_updated';return false; }
      return true;
    } catch (error) {
      if (this.current(n)) {
        const fields=error as Object as Fields;
        this.guardError=Wire.bool(fields,'resultUnknown') ? 'result_unknown' : Wire.text(fields,'code')==='bad_meeting_guard' ? 'bad_meeting_guard' : 'failed';
      }
      return false;
    } finally { if (this.revision===n) this.guardSaving=false; }
  }
}
