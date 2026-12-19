import { isSettingsV2CategoryPage } from './SettingsV2Registry.ts';

export const phoneAppearancePages: string[] = [
  'phone_look_color', 'phone_look_style', 'phone_look_navigation', 'phone_look_layout', 'phone_look_scheme'
];

const coreGroups: Record<string,string[]> = {
  'assistant':['models','assistant','integrations','machines'],
  'device':['notifications','about'],
  'hub':['phone_hubs']
};
const advancedGroups: Record<string,string[]> = {
  'assistant':['labs','standing_authorizations','assistant_watches','owner_approval','saved_prompts','weekly_review','memory','phone_knowledge_selection','phone_meeting_options','phone_agent_options'],
  'device':['navigation_order','assistant_notifications','push_intercepts','appearance','phone_language_options','phone_live_screen','translation','storage','phone_health_reports','phone_native_alarms','phone_xiaoyi','phone'],
  'hub':['hub_update','managers','phone_look_avatar','phone_pairing']
};
export const phoneSettingsSearchCatalog:string[] = [
  'models','assistant','labs','standing_authorizations','assistant_watches','owner_approval','saved_prompts','weekly_review','memory','integrations','phone_agent_options','appearance',
  'navigation_order','phone_language_options','notifications','assistant_notifications','urgent_calls','push_intercepts','translation','storage','about','phone_hubs','sharing_links','hub_update','managers','phone_look_avatar','phone_pairing',
  'triage','phone_agent_followup','phone_claude_config','phone_codex_config','phone_agy_config','phone_look_color','phone_look_style','phone_look_scheme',
  'phone_look_conversation_layout',
  'phone_knowledge_selection','phone_meeting_options','phone_live_screen','phone_agent_layout','phone_health_reports','phone_xiaoyi','phone','phone_native_alarms','machines','devices'
];

export function phoneSettingsRows(advanced:boolean,group:string,paired:boolean,hasLiveScreen:boolean=false,hasAlarms:boolean=false):string[] {
  const rows=(advanced ? advancedGroups : coreGroups)[group] || [];
  return rows.filter((id:string)=>{
    if (id==='phone_native_alarms') return hasAlarms;
    if (id==='phone_live_screen') return hasLiveScreen;
    if (['phone_hubs','hub_update','managers'].includes(id)) return paired;
    return true;
  });
}

export function phoneAppearancePage(page: string): boolean {
  return page === 'appearance' || page === 'phone_look_avatar' || page === 'phone_look_conversation_layout' ||
    phoneAppearancePages.includes(page);
}

export function phoneSettingsLink(page: string): string {
  if (page === 'phone_agent_layout') return 'phone_look_layout';
  if (isSettingsV2CategoryPage(page)) return page;
  if (phoneAppearancePage(page) || ['labs','assistant_watches','integrations','phone_agent_options','phone_language_options','phone_meeting_options','phone_knowledge_selection',
    'machines','phone_settings_advanced','phone_inbox_sources','phone_default_permissions','phone_hubs','sharing_links','about','storage','phone_pairing','phone_live_screen','phone_native_alarms','phone_health_reports','phone_xiaoyi'].includes(page)) return page;
  return '';
}

export function pushPhoneSetting(trail: string[], link: string): string[] {
  const page = phoneSettingsLink(link);
  return !page || trail[trail.length - 1] === page ? trail : trail.concat([page]);
}

export function phoneHubUpdateMessage(state:string,newer:boolean,channel:string):string {
  if (['downloading','waiting_idle','restarting','confirming'].includes(state)) return 'admin_hub_state_'+state;
  return newer ? (channel==='docker' ? 'phone_hub_new_image' : 'phone_hub_update_available') : '';
}
