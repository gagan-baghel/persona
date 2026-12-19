import { common } from '@kit.AbilityKit';
import { contact } from '@kit.ContactsKit';
import { calendarManager } from '@kit.CalendarKit';
import { geoLocationManager } from '@kit.LocationKit';
import { i18n } from '@kit.LocalizationKit';
import { Wire } from '../models/Wire';

export interface NativePhoneWritePlan {
  before: Record<string, Object>;
  after: Record<string, Object>;
  execute: (admit: () => boolean) => Promise<Record<string, Object>>;
}

export interface CalendarEditPageResult {
  ok: boolean;
  opened: boolean;
  id: string;
  reason?: string;
}

function text(args: Record<string, Object>, key: string, maximum: number = 1000): string {
  if (!Wire.has(args, key)) return '';
  const value = args[key];
  if (typeof value !== 'string' || value.length > maximum || value.includes('\u0000')) throw new Error('invalid_phone_argument');
  return value.trim();
}
function admitted(admit: () => boolean): void { if (!admit()) throw new Error('phone_action_cancelled'); }
function copyContact(value: contact.Contact): contact.Contact { return JSON.parse(JSON.stringify(value)) as contact.Contact; }
function copyEvent(value: calendarManager.Event): calendarManager.Event { return JSON.parse(JSON.stringify(value)) as calendarManager.Event; }
function fingerprint(value: Object): string { return JSON.stringify(value); }
function contactResult(value: contact.Contact, id: string = ''): Record<string, Object> {
  return Wire.payload(['id', 'name', 'company', 'job_title', 'phones', 'emails', 'birthday'], [
    id || value.key || String(value.id || ''), value.name?.fullName || '', value.organization?.name || '', value.organization?.title || '',
    (value.phoneNumbers || []).map((phone: contact.PhoneNumber): Object => Wire.payload(['label', 'number'], [phone.labelName || 'other', phone.phoneNumber])),
    (value.emails || []).map((email: contact.Email): Object => Wire.payload(['label', 'email'], [email.labelName || 'other', email.email])),
    (value.events || []).find((event: contact.Event) => event.labelId === contact.Event.EVENT_BIRTHDAY)?.eventDate || ''
  ]);
}
function labeled(args: Record<string, Object>, key: string): Record<string, Object>[] {
  if (!Wire.has(args, key)) return [];
  if (!Array.isArray(args[key]) || (args[key] as Object[]).length > 20) throw new Error('invalid_phone_argument');
  return (args[key] as Object[]).map((entry: Object): Record<string, Object> => {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) throw new Error('invalid_phone_argument');
    const row = Wire.record(entry), value = text(row, 'value', 256), label = text(row, 'label', 40) || 'other';
    if (!value) throw new Error('invalid_phone_argument');
    return Wire.payload(['value', 'label'], [value, label]);
  });
}
function mergedField(previous: string, args: Record<string, Object>, key: string, replace: boolean): string {
  if (!Wire.has(args, key)) return previous;
  const value = text(args, key);
  if (!replace && previous && value !== previous) throw new Error('contact_replace_required');
  return value;
}

/** Prepare the exact before/after shown by the phone confirmation; never mutate until final admission. */
export async function prepareContactWrite(context: common.UIAbilityContext, args: Record<string, Object>, update: boolean): Promise<NativePhoneWritePlan> {
  const id = text(args, 'id', 256);
  if (update && !id) throw new Error('contact_id_required');
  const key = update && /^\d+$/.test(id) ? await contact.queryKey(context, Number(id)) : id;
  const previous: contact.Contact = update ? await contact.queryContact(context, key) : {};
  if (update && (!previous || previous.id === contact.Contact.INVALID_CONTACT_ID)) throw new Error('contact_not_found');
  const before = update ? contactResult(previous) : Wire.payload([], []), baseline = fingerprint(previous);
  const next = copyContact(previous), replace = Wire.bool(args, 'replace');
  const attributes: contact.Attribute[] = [];
  const name = previous.name || { fullName: '' }, organization = previous.organization || { name: '' };
  const changesName = Wire.has(args, 'given_name') || Wire.has(args, 'family_name');
  if (changesName && !replace && name.fullName && !name.givenName && !name.familyName && !name.middleName) throw new Error('contact_replace_required');
  const given = mergedField(name.givenName || '', args, 'given_name', replace), family = mergedField(name.familyName || '', args, 'family_name', replace);
  if (changesName) {
    attributes.push(contact.Attribute.ATTR_NAME);
    const edited = next.name || { fullName: '' };
    edited.givenName = given; edited.familyName = family;
    edited.fullName = [name.namePrefix || '', given, name.middleName || '', family, name.nameSuffix || ''].filter((part: string) => !!part).join(' ');
    next.name = edited;
  }
  const company = mergedField(organization.name || '', args, 'company', replace), job = mergedField(organization.title || '', args, 'job_title', replace);
  if (Wire.has(args, 'company') || Wire.has(args, 'job_title')) { attributes.push(contact.Attribute.ATTR_ORGANIZATION); next.organization = { name: company, title: job }; }
  if (Wire.has(args, 'phones')) {
    attributes.push(contact.Attribute.ATTR_PHONE);
    const phones = replace ? [] : (next.phoneNumbers || []).slice();
    for (const row of labeled(args, 'phones')) {
      const value = Wire.text(row, 'value');
      if (!phones.some((phone: contact.PhoneNumber) => phone.phoneNumber.replace(/[\s()-]/g, '') === value.replace(/[\s()-]/g, ''))) {
        phones.push({ phoneNumber: value, labelName: Wire.text(row, 'label'), labelId: 0 });
      }
    }
    if (phones.length > 200) throw new Error('contact_limit'); next.phoneNumbers = phones;
  }
  if (Wire.has(args, 'emails')) {
    attributes.push(contact.Attribute.ATTR_EMAIL);
    const emails = replace ? [] : (next.emails || []).slice();
    for (const row of labeled(args, 'emails')) {
      const value = Wire.text(row, 'value');
      if (!emails.some((email: contact.Email) => email.email.toLocaleLowerCase() === value.toLocaleLowerCase())) {
        emails.push({ email: value, labelName: Wire.text(row, 'label'), labelId: 0 });
      }
    }
    if (emails.length > 200) throw new Error('contact_limit'); next.emails = emails;
  }
  if (!update && !next.name?.fullName && !next.organization?.name) throw new Error('contact_name_required');
  if (update && fingerprint(next) === baseline) throw new Error('contact_no_changes');
  const after = contactResult(next);
  return { before: before, after: after, execute: async (admit: () => boolean): Promise<Record<string, Object>> => {
    admitted(admit);
    if (update) {
      const current = await contact.queryContact(context, key);
      if (fingerprint(current) !== baseline) throw new Error('contact_changed');
      const patch: contact.Contact = { id: previous.id, key: previous.key };
      if (attributes.includes(contact.Attribute.ATTR_NAME)) patch.name = next.name;
      if (attributes.includes(contact.Attribute.ATTR_ORGANIZATION)) patch.organization = next.organization;
      if (attributes.includes(contact.Attribute.ATTR_PHONE)) patch.phoneNumbers = next.phoneNumbers;
      if (attributes.includes(contact.Attribute.ATTR_EMAIL)) patch.emails = next.emails;
      admitted(admit); await contact.updateContact(context, patch, { attributes: attributes });
      return Wire.payload(['ok', 'contact'], [true, after]);
    }
    admitted(admit); const created = await contact.addContact(context, next);
    if (!Number.isSafeInteger(created) || created <= 0) throw new Error('contact_not_saved');
    return Wire.payload(['ok', 'contact'], [true, contactResult(next, String(created))]);
  } };
}

interface CalendarMatch { calendar: calendarManager.Calendar; event: calendarManager.Event; }
export function hasNativeRecurrence(event: calendarManager.Event): boolean {
  const rule = event.recurrenceRule;
  if (!rule) return false;
  // API 26 projects an explicit -1 sentinel even for a non-repeating event.
  // Unknown frequencies or additional rule fields remain conservatively blocked.
  return Number(rule.recurrenceFrequency) !== -1 || Object.keys(rule).some((key: string): boolean => key !== 'recurrenceFrequency');
}

function isKnownRecurrenceFrequency(rule: calendarManager.RecurrenceRule | undefined): boolean {
  if (!rule) return false;
  const freq = Number(rule.recurrenceFrequency);
  return freq === 0 || freq === 1 || freq === 2 || freq === 3;
}

function supportsOccurrenceSplit(calendar: calendarManager.Calendar): boolean {
  return typeof calendar.addEvent === 'function';
}

async function calendarEvent(context: common.UIAbilityContext, id: number): Promise<CalendarMatch> {
  const matches: CalendarMatch[] = [];
  for (const calendar of await calendarManager.getCalendarManager(context).getAllCalendars()) {
    const events = await calendar.getEvents(calendarManager.EventFilter.filterById([id]), ['id', 'type', 'title', 'startTime', 'endTime', 'isAllDay', 'description', 'timeZone', 'location', 'service', 'attendee', 'reminderTime', 'identifier', 'isLunar', 'recurrenceRule']);
    for (const event of events) if (event.id === id) matches.push({ calendar: calendar, event: event });
  }
  if (matches.length !== 1) throw new Error(matches.length ? 'calendar_event_ambiguous' : 'calendar_event_not_found');
  return matches[0];
}
function instant(value: string): number {
  const number = Date.parse(value);
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d(?:\.\d{1,3})?)?(?:Z|[+-]\d\d:\d\d)$/.test(value) || !Number.isFinite(number)) throw new Error('invalid_calendar_time');
  return number;
}
function eventResult(event: calendarManager.Event, calendar: calendarManager.Calendar): Record<string, Object> {
  const account = calendar.getAccount();
  return Wire.payload(['id', 'title', 'start', 'end', 'all_day', 'calendar', 'location', 'notes', 'recurring'], [String(event.id || ''),
    event.title || '', new Date(event.startTime).toISOString(), new Date(event.endTime).toISOString(), !!event.isAllDay,
    account.displayName || account.name || '', event.location?.location || '', event.description || '', hasNativeRecurrence(event)]);
}

function stripEventIdAndRule(event: calendarManager.Event, keepRule: boolean): calendarManager.Event {
  const created: calendarManager.Event = {
    type: event.type,
    title: event.title || '',
    startTime: event.startTime,
    endTime: event.endTime,
    isAllDay: !!event.isAllDay,
    description: event.description || ''
  };
  if (event.timeZone) created.timeZone = event.timeZone;
  if (event.location) created.location = event.location;
  if (event.attendee) created.attendee = event.attendee;
  if (event.reminderTime) created.reminderTime = event.reminderTime;
  if (event.isLunar !== undefined) created.isLunar = event.isLunar;
  if (keepRule && event.recurrenceRule) {
    created.recurrenceRule = JSON.parse(JSON.stringify(event.recurrenceRule)) as calendarManager.RecurrenceRule;
  }
  return created;
}

export async function prepareCalendarWrite(context: common.UIAbilityContext, args: Record<string, Object>, remove: boolean): Promise<NativePhoneWritePlan> {
  const raw = text(args, 'id', 64), id = Number(raw);
  if (!/^\d+$/.test(raw) || !Number.isSafeInteger(id) || id <= 0) throw new Error('invalid_calendar_id');
  const match = await calendarEvent(context, id), baseline = fingerprint(match.event);
  const recurring = hasNativeRecurrence(match.event);
  const hasOccurrenceArg = Wire.has(args, 'occurrence_start') && text(args, 'occurrence_start', 64).length > 0;
  const rawSpan = Wire.has(args, 'span') ? text(args, 'span', 16) : 'this';
  if (rawSpan !== 'this' && rawSpan !== 'future') throw new Error('invalid_phone_argument');

  // Recurring events ALWAYS require explicit occurrence_start AND a calendar capable of atomic occurrence splitting.
  if (recurring) {
    if (!hasOccurrenceArg || !isKnownRecurrenceFrequency(match.event.recurrenceRule) || !supportsOccurrenceSplit(match.calendar)) {
      throw new Error('calendar_occurrence_unsupported');
    }
    let occStart = instant(text(args, 'occurrence_start', 64));
    const duration = Math.max(60000, match.event.endTime - match.event.startTime);
    let occEnd = occStart + duration;
    // Verify the occurrence exists via API 18+ queryEventInstances and snap to the exact instance start time
    // required by @ohos.calendarManager RecurrenceRule.excludedDates.
    if (typeof match.calendar.queryEventInstances === 'function') {
      const instances = await match.calendar.queryEventInstances(occStart - 86400000, occStart + 86400000, [id]);
      const hit = (instances || []).find((inst: calendarManager.Event): boolean => {
        const instStart = typeof inst.instanceStartTime === 'number' && inst.instanceStartTime > 0 ? inst.instanceStartTime : inst.startTime;
        return Math.abs(instStart - occStart) < 60000;
      });
      if (!hit) throw new Error('calendar_occurrence_not_found');
      const hitStart = typeof hit.instanceStartTime === 'number' && hit.instanceStartTime > 0 ? hit.instanceStartTime : hit.startTime;
      const hitEnd = typeof hit.instanceEndTime === 'number' && hit.instanceEndTime > 0 ? hit.instanceEndTime : hit.endTime;
      occStart = hitStart;
      if (hitEnd > hitStart) occEnd = hitEnd;
    }

    const occBeforeEvent = copyEvent(match.event);
    occBeforeEvent.startTime = occStart;
    occBeforeEvent.endTime = occEnd;
    const before = eventResult(occBeforeEvent, match.calendar);
    before['occurrence_start'] = new Date(occStart).toISOString();
    before['span'] = rawSpan;

    const editedOccurrence = copyEvent(occBeforeEvent);
    if (!remove) {
      if (Wire.has(args, 'title')) { editedOccurrence.title = text(args, 'title'); if (!editedOccurrence.title) throw new Error('calendar_title_required'); }
      if (Wire.has(args, 'start')) {
        const occDur = editedOccurrence.endTime - editedOccurrence.startTime;
        editedOccurrence.startTime = instant(text(args, 'start'));
        if (!Wire.has(args, 'end')) editedOccurrence.endTime = editedOccurrence.startTime + occDur;
      }
      if (Wire.has(args, 'end')) editedOccurrence.endTime = instant(text(args, 'end'));
      if (editedOccurrence.endTime <= editedOccurrence.startTime) throw new Error('invalid_calendar_time');
      if (Wire.has(args, 'location')) editedOccurrence.location = { location: text(args, 'location') };
      if (Wire.has(args, 'notes')) { text(args, 'notes', 10000); editedOccurrence.description = args['notes'] as string; }
      if (Wire.has(args, 'all_day')) { if (typeof args['all_day'] !== 'boolean') throw new Error('invalid_phone_argument'); editedOccurrence.isAllDay = Wire.bool(args, 'all_day'); }
      if (fingerprint(editedOccurrence) === fingerprint(occBeforeEvent)) throw new Error('calendar_no_changes');
    }

    const after = remove
      ? Wire.payload(['deleted', 'span', 'occurrence_start'], [true, rawSpan, new Date(occStart).toISOString()])
      : eventResult(editedOccurrence, match.calendar);
    if (!remove) {
      after['span'] = rawSpan;
      after['occurrence_start'] = new Date(occStart).toISOString();
    }

    return {
      before: before,
      after: after,
      execute: async (admit: () => boolean): Promise<Record<string, Object>> => {
        admitted(admit);
        const current = await calendarEvent(context, id);
        if (fingerprint(current.event) !== baseline) throw new Error('calendar_event_changed');
        admitted(admit);

        if (rawSpan === 'this') {
          // Exclude only this exact snapped occurrence from the parent series.
          const updatedSeries = copyEvent(current.event);
          const rule: calendarManager.RecurrenceRule = updatedSeries.recurrenceRule
            ? (JSON.parse(JSON.stringify(updatedSeries.recurrenceRule)) as calendarManager.RecurrenceRule)
            : { recurrenceFrequency: calendarManager.RecurrenceFrequency.DAILY };
          const excluded = (rule.excludedDates || []).slice();
          if (!excluded.includes(occStart)) excluded.push(occStart);
          rule.excludedDates = excluded;
          updatedSeries.recurrenceRule = rule;
          await current.calendar.updateEvent(updatedSeries);

          if (remove) {
            return Wire.payload(['ok', 'id', 'span', 'occurrence_start', 'deleted'], [true, raw, 'this', new Date(occStart).toISOString(), true]);
          }
          const detached = stripEventIdAndRule(editedOccurrence, false);
          let createdId = -1;
          try {
            createdId = await current.calendar.addEvent(detached);
            if (!Number.isSafeInteger(createdId) || createdId <= 0) throw new Error('calendar_event_not_saved');
          } catch (err) {
            // Rollback parent series excludedDates mutation if creating the detached occurrence fails.
            try { await current.calendar.updateEvent(current.event); } catch (_) { }
            throw err as Error;
          }
          const resultEvent = eventResult(detached, current.calendar);
          resultEvent['id'] = String(createdId);
          resultEvent['span'] = 'this';
          return Wire.payload(['ok', 'id', 'series_id', 'span', 'occurrence_start', 'event'], [true, String(createdId), raw, 'this', new Date(occStart).toISOString(), resultEvent]);
        }

        // span === 'future'
        if (remove) {
          if (occStart <= current.event.startTime) {
            await current.calendar.deleteEvent(id);
          } else {
            const truncated = copyEvent(current.event);
            const rule: calendarManager.RecurrenceRule = truncated.recurrenceRule
              ? (JSON.parse(JSON.stringify(truncated.recurrenceRule)) as calendarManager.RecurrenceRule)
              : { recurrenceFrequency: calendarManager.RecurrenceFrequency.DAILY };
            rule.expire = occStart - 1;
            truncated.recurrenceRule = rule;
            await current.calendar.updateEvent(truncated);
          }
          return Wire.payload(['ok', 'id', 'span', 'occurrence_start', 'deleted'], [true, raw, 'future', new Date(occStart).toISOString(), true]);
        }

        // Update this and all future occurrences
        if (occStart <= current.event.startTime) {
          await current.calendar.updateEvent(editedOccurrence);
          return Wire.payload(['ok', 'id', 'span', 'occurrence_start', 'event'], [true, raw, 'future', new Date(occStart).toISOString(), after]);
        }
        let elapsedBeforeOcc = 0;
        if (current.event.recurrenceRule && typeof current.event.recurrenceRule.count === 'number' && current.event.recurrenceRule.count > 0) {
          if (typeof current.calendar.queryEventInstances === 'function') {
            try {
              const prior = await current.calendar.queryEventInstances(current.event.startTime, occStart - 1, [id]);
              elapsedBeforeOcc = prior.filter((inst: calendarManager.Event): boolean => {
                const instStart = typeof inst.instanceStartTime === 'number' && inst.instanceStartTime > 0 ? inst.instanceStartTime : inst.startTime;
                return instStart < occStart;
              }).length;
            } catch (_) {
              elapsedBeforeOcc = 1;
            }
          } else {
            elapsedBeforeOcc = 1;
          }
        }
        const truncatedSeries = copyEvent(current.event);
        const oldRule: calendarManager.RecurrenceRule = truncatedSeries.recurrenceRule
          ? (JSON.parse(JSON.stringify(truncatedSeries.recurrenceRule)) as calendarManager.RecurrenceRule)
          : { recurrenceFrequency: calendarManager.RecurrenceFrequency.DAILY };
        oldRule.expire = occStart - 1;
        truncatedSeries.recurrenceRule = oldRule;
        await current.calendar.updateEvent(truncatedSeries);

        const futureSeries = stripEventIdAndRule(editedOccurrence, true);
        if (futureSeries.recurrenceRule) {
          if (typeof futureSeries.recurrenceRule.count === 'number' && futureSeries.recurrenceRule.count > 0 && elapsedBeforeOcc > 0) {
            futureSeries.recurrenceRule.count = Math.max(1, futureSeries.recurrenceRule.count - elapsedBeforeOcc);
          }
          if (futureSeries.recurrenceRule.excludedDates) {
            futureSeries.recurrenceRule.excludedDates = futureSeries.recurrenceRule.excludedDates.filter((ts: number) => ts >= futureSeries.startTime);
          }
        }
        let newSeriesId = -1;
        try {
          newSeriesId = await current.calendar.addEvent(futureSeries);
          if (!Number.isSafeInteger(newSeriesId) || newSeriesId <= 0) throw new Error('calendar_event_not_saved');
        } catch (err) {
          // Rollback parent series expiration if creating the replacement future series fails.
          try { await current.calendar.updateEvent(current.event); } catch (_) { }
          throw err as Error;
        }
        const resultEvent = eventResult(futureSeries, current.calendar);
        resultEvent['id'] = String(newSeriesId);
        resultEvent['span'] = 'future';
        return Wire.payload(['ok', 'id', 'series_id', 'span', 'occurrence_start', 'event'], [true, String(newSeriesId), raw, 'future', new Date(occStart).toISOString(), resultEvent]);
      }
    };
  }

  // Non-recurring event
  if (hasOccurrenceArg || rawSpan !== 'this') throw new Error('calendar_occurrence_unsupported');
  const before = eventResult(match.event, match.calendar);
  const next = copyEvent(match.event);
  if (!remove) {
    if (Wire.has(args, 'title')) { next.title = text(args, 'title'); if (!next.title) throw new Error('calendar_title_required'); }
    if (Wire.has(args, 'start')) { const duration = next.endTime - next.startTime; next.startTime = instant(text(args, 'start')); if (!Wire.has(args, 'end')) next.endTime = next.startTime + duration; }
    if (Wire.has(args, 'end')) next.endTime = instant(text(args, 'end'));
    if (next.endTime <= next.startTime) throw new Error('invalid_calendar_time');
    if (Wire.has(args, 'location')) next.location = { location: text(args, 'location') };
    if (Wire.has(args, 'notes')) { text(args, 'notes', 10000); next.description = args['notes'] as string; }
    if (Wire.has(args, 'all_day')) { if (typeof args['all_day'] !== 'boolean') throw new Error('invalid_phone_argument'); next.isAllDay = Wire.bool(args, 'all_day'); }
    if (fingerprint(next) === baseline) throw new Error('calendar_no_changes');
  }
  const after = remove ? Wire.payload(['deleted'], [true]) : eventResult(next, match.calendar);
  return { before: before, after: after, execute: async (admit: () => boolean): Promise<Record<string, Object>> => {
    admitted(admit); const current = await calendarEvent(context, id);
    if (fingerprint(current.event) !== baseline) throw new Error('calendar_event_changed');
    admitted(admit);
    if (remove) await current.calendar.deleteEvent(id); else await current.calendar.updateEvent(next);
    return Wire.payload(['ok', 'id', 'event'], [true, raw, after]);
  } };
}

/**
 * Guarded API 26 helper invoking `calendarManager.Calendar.openEventEditPage(id)` so users can
 * edit complex or recurring events natively in the HarmonyOS Calendar UI.
 */
export async function openNativeCalendarEventEditPage(
  context: common.UIAbilityContext | undefined,
  eventId: string | number
): Promise<CalendarEditPageResult> {
  const raw = String(eventId || '').trim();
  const id = Number(raw);
  if (!context || !/^\d+$/.test(raw) || !Number.isSafeInteger(id) || id <= 0) {
    return { ok: false, opened: false, id: raw, reason: 'invalid_calendar_id' };
  }
  try {
    if (!canIUse('SystemCapability.Applications.CalendarData')) {
      return { ok: false, opened: false, id: raw, reason: 'capability_unavailable' };
    }
    const match = await calendarEvent(context, id);
    if (typeof match.calendar.openEventEditPage !== 'function') {
      return { ok: false, opened: false, id: raw, reason: 'api_unavailable' };
    }
    await match.calendar.openEventEditPage(id);
    return { ok: true, opened: true, id: raw };
  } catch (error) {
    return { ok: false, opened: false, id: raw, reason: (error as Error).message || 'calendar_edit_page_failed' };
  }
}

export async function searchNativePlaces(args: Record<string, Object>): Promise<Record<string, Object>> {
  const query = text(args, 'query', 1000), rawLimit = Wire.has(args, 'limit') ? args['limit'] : 5;
  if (!query || typeof rawLimit !== 'number' || !Number.isInteger(rawLimit) || rawLimit < 1 || rawLimit > 10) throw new Error('invalid_phone_argument');
  const found = await geoLocationManager.getAddressesFromLocationName({ description: query, maxItems: rawLimit, locale: i18n.getSystemLocale() });
  const results = found.slice(0, rawLimit).map((place: geoLocationManager.GeoAddress): Object => {
    const parts: string[] = [place.countryName || '', place.administrativeArea || '', place.locality || '', place.subLocality || '', place.roadName || '', place.premises || ''];
    const result = Wire.payload(['name', 'address'], [place.placeName || '', parts.filter((part: string) => !!part).join(', ')]);
    if (typeof place.latitude === 'number' && Number.isFinite(place.latitude)) result['latitude'] = place.latitude;
    if (typeof place.longitude === 'number' && Number.isFinite(place.longitude)) result['longitude'] = place.longitude;
    return result;
  });
  return Wire.payload(['query', 'count', 'results'], [query, results.length, results]);
}
