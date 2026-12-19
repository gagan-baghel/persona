/**
 * Canonical catalog of HarmonyOS `phone_*` MCP tools (41 tools across 13 domains)
 * plus pure-TS validation, polyline simplification, health snapshot projection,
 * workout splits/HR aggregation, and device diagnostics helpers matching iOS/server schemas.
 */

export const PERM_CONTACTS_READ: string = 'ohos.permission.READ_CONTACTS';
export const PERM_CONTACTS_WRITE: string = 'ohos.permission.WRITE_CONTACTS';
export const PERM_CALENDAR_READ: string = 'ohos.permission.READ_CALENDAR';
export const PERM_CALENDAR_WRITE: string = 'ohos.permission.WRITE_CALENDAR';
export const PERM_LOCATION: string = 'ohos.permission.APPROXIMATELY_LOCATION';
export const PERM_PASTEBOARD_READ: string = 'ohos.permission.READ_PASTEBOARD';
export const PERM_PHOTOS_READ: string = 'ohos.permission.READ_IMAGEVIDEO';

export const SYSCAP_GEOCODER: string = 'SystemCapability.Location.Location.Geocoder';
export const SYSCAP_REMINDER_AGENT: string = 'SystemCapability.Notification.ReminderAgent';
export const SYSCAP_HEALTH_STORE: string = 'SystemCapability.Health.HealthStore';
export const SYSCAP_HEALTH_SERVICE: string = 'SystemCapability.Health.HealthService';
export const SYSCAP_PHOTOS: string = 'SystemCapability.FileManagement.PhotoAccessHelper.Core';
export const SYSCAP_MAP_CORE: string = 'SystemCapability.Map.Core';
export const SYSCAP_AVSESSION_CORE: string = 'SystemCapability.Multimedia.AVSession.Core';
export const SYSCAP_AVSESSION_MANAGER: string = 'SystemCapability.Multimedia.AVSession.Manager';
export const SYSCAP_ABILITY_RUNTIME: string = 'SystemCapability.Ability.AbilityRuntime.Core';
export const SYSCAP_TELEPHONY_CALL: string = 'SystemCapability.Telephony.CallManager';
export const SYSCAP_CONTACTS_APP: string = 'SystemCapability.Applications.Contacts';
export const SYSCAP_CALENDAR_DATA: string = 'SystemCapability.Applications.CalendarData';
export const SYSCAP_VISION_OCR: string = 'SystemCapability.AI.OCR.TextRecognition';
export const SYSCAP_VISION_DOCSCAN: string = 'SystemCapability.AI.Component.DocScan';
export const SYSCAP_NLP_TEXT: string = 'SystemCapability.AI.NaturalLanguage.TextProcessing';
export const SYSCAP_PASTEBOARD: string = 'SystemCapability.MiscServices.Pasteboard';

export const HEALTH_SUMMARY_METRICS: string[] = [
  'steps',
  'distance',
  'active_energy',
  'heart_rate',
  'resting_heart_rate',
  'sleep',
  'weight'
];

export const HEALTH_WRITE_METRICS: string[] = [
  'steps',
  'distance',
  'active_energy',
  'weight',
  'sleep'
];

export const HEALTH_WRITE_UNITS: Record<string, string> = {
  steps: 'count',
  distance: 'm',
  active_energy: 'kcal',
  weight: 'kg'
};

export const HEALTH_WRITE_LIMITS: Record<string, number> = {
  steps: 100000,
  distance: 300000,
  active_energy: 10000,
  weight: 500
};

export const WORKOUT_ACTIVITY_NAMES: string[] = [
  'cycling',
  'hiking',
  'interval_training',
  'running',
  'strength_training',
  'swimming',
  'walking',
  'yoga'
];

export const HEALTH_SNAPSHOT_MAX_AGE_MS: number = 48 * 60 * 60 * 1000;
export const HEALTH_SNAPSHOT_REFRESH_MS: number = 15 * 60 * 1000;
export const HEALTH_WATCH_MAX_TYPES: number = 40;
export const HEALTH_WATCH_MAX_SAMPLES: number = 2000;
export const HEALTH_WATCH_WINDOW_DAYS: number = 7;

export interface HealthCatalogEntry {
  name: string;
  identifier: string;
  kind: 'quantity' | 'category' | 'workout' | 'correlation' | 'activity_summary';
  unit: string;
  helperKey: string;
}

export const HEALTH_TYPE_CATALOG: HealthCatalogEntry[] = [
  { name: 'step_count', identifier: 'HealthStore.dailyActivities.step', kind: 'quantity', unit: 'count', helperKey: 'dailyActivities' },
  { name: 'distance_walking_running', identifier: 'HealthStore.dailyActivities.distance', kind: 'quantity', unit: 'm', helperKey: 'dailyActivities' },
  { name: 'active_energy_burned', identifier: 'HealthStore.dailyActivities.calorie', kind: 'quantity', unit: 'kcal', helperKey: 'dailyActivities' },
  { name: 'heart_rate', identifier: 'HealthStore.heartRate', kind: 'quantity', unit: 'count/min', helperKey: 'heartRate' },
  { name: 'resting_heart_rate', identifier: 'HealthStore.restingHeartRate', kind: 'quantity', unit: 'count/min', helperKey: 'restingHeartRate' },
  { name: 'heart_rate_variability_sdnn', identifier: 'HealthStore.heartRateVariability', kind: 'quantity', unit: 'ms', helperKey: 'heartRateVariability' },
  { name: 'oxygen_saturation', identifier: 'HealthStore.bloodOxygenSaturation', kind: 'quantity', unit: '%', helperKey: 'bloodOxygenSaturation' },
  { name: 'body_temperature', identifier: 'HealthStore.bodyTemperature', kind: 'quantity', unit: 'degC', helperKey: 'bodyTemperature' },
  { name: 'skin_temperature', identifier: 'HealthStore.skinTemperature', kind: 'quantity', unit: 'degC', helperKey: 'skinTemperature' },
  { name: 'height', identifier: 'HealthStore.height', kind: 'quantity', unit: 'm', helperKey: 'height' },
  { name: 'body_mass', identifier: 'HealthStore.weight', kind: 'quantity', unit: 'kg', helperKey: 'weight' },
  { name: 'stress', identifier: 'HealthStore.stress', kind: 'quantity', unit: 'score', helperKey: 'stress' },
  { name: 'blood_pressure', identifier: 'HealthStore.bloodPressure', kind: 'correlation', unit: 'mmHg', helperKey: 'bloodPressure' },
  { name: 'sleep_analysis', identifier: 'HealthStore.sleepRecord', kind: 'category', unit: 'h', helperKey: 'sleepRecord' },
  { name: 'workout', identifier: 'HealthStore.exerciseSequence', kind: 'workout', unit: '', helperKey: 'exerciseSequence' },
  { name: 'activity_summary', identifier: 'HealthStore.dailyActivities', kind: 'activity_summary', unit: '', helperKey: 'dailyActivities' }
];

export interface PhoneToolSpec {
  name: string;
  description: string;
  source: string;
  inputSchema: Record<string, Object>;
  permissions: string[];
  syscaps: string[];
  foregroundOnly: boolean;
  write: boolean;
}

function makePayload(keys: string[], values: Object[]): Record<string, Object> {
  const result: Record<string, Object> = {};
  const count = Math.min(keys.length, values.length);
  for (let i = 0; i < count; i++) {
    result[keys[i]] = values[i];
  }
  return result;
}

function stringProp(description: string, enumValues?: string[]): Record<string, Object> {
  const prop = makePayload(['type', 'description'], ['string', description]);
  if (enumValues && enumValues.length > 0) {
    prop['enum'] = enumValues;
  }
  return prop;
}

function numberProp(description: string): Record<string, Object> {
  return makePayload(['type', 'description'], ['number', description]);
}

function integerProp(description: string, min: number, max: number): Record<string, Object> {
  return makePayload(['type', 'description', 'minimum', 'maximum'], ['integer', description, min, max]);
}

function booleanProp(description: string): Record<string, Object> {
  return makePayload(['type', 'description'], ['boolean', description]);
}

function arrayProp(description: string, itemSchema: Record<string, Object>, maxItems?: number): Record<string, Object> {
  const prop = makePayload(['type', 'description', 'items'], ['array', description, itemSchema]);
  if (typeof maxItems === 'number') {
    prop['maxItems'] = maxItems;
  }
  return prop;
}

function objSchema(properties: Record<string, Object> = {}, required: string[] = []): Record<string, Object> {
  const schema = makePayload(['type', 'additionalProperties'], ['object', false]);
  if (Object.keys(properties).length > 0) schema['properties'] = properties;
  if (required.length > 0) schema['required'] = required;
  return schema;
}

function labeledProp(): Record<string, Object> {
  return makePayload(['type', 'maxItems', 'items'], [
    'array',
    20,
    objSchema(
      makePayload(
        ['value', 'label'],
        [stringProp('Phone number or email address.'), stringProp('Optional mobile, home, work, main or other label.')]
      ),
      ['value']
    )
  ]);
}

function contactProps(update: boolean): Record<string, Object> {
  const properties = makePayload(
    ['given_name', 'family_name', 'company', 'job_title', 'phones', 'emails'],
    [
      stringProp('First name.'),
      stringProp('Family name.'),
      stringProp('Company.'),
      stringProp('Job title.'),
      labeledProp(),
      labeledProp()
    ]
  );
  if (update) {
    properties['id'] = stringProp('Contact id returned by phone_contacts_search.');
    properties['replace'] = booleanProp('Explicitly overwrite populated fields and replace provided phone/email lists. Default false.');
  }
  return properties;
}

function calendarChangeProps(remove: boolean): Record<string, Object> {
  const properties = makePayload(
    ['id', 'occurrence_start', 'span'],
    [
      stringProp('Event id returned by phone_calendar_events.'),
      stringProp('For a repeating event: the start of the occurrence to change or delete, ISO 8601 with timezone.'),
      stringProp('this (default): only this occurrence; future: this and all later occurrences.', ['this', 'future'])
    ]
  );
  if (!remove) {
    properties['title'] = stringProp('New title.');
    properties['start'] = stringProp('New start, ISO 8601 with timezone.');
    properties['end'] = stringProp('New end, ISO 8601 with timezone.');
    properties['location'] = stringProp('New location.');
    properties['notes'] = stringProp('New notes.');
    properties['all_day'] = booleanProp('Whether the event is all-day.');
  }
  return properties;
}

function toolSpec(
  name: string,
  description: string,
  source: string,
  inputSchema: Record<string, Object>,
  permissions: string[] = [],
  syscaps: string[] = [],
  foregroundOnly: boolean = false,
  write: boolean = false
): PhoneToolSpec {
  return {
    name: name,
    description: description,
    source: source,
    inputSchema: inputSchema,
    permissions: permissions,
    syscaps: syscaps,
    foregroundOnly: foregroundOnly,
    write: write
  };
}

export function buildPhoneToolsCatalog(): PhoneToolSpec[] {
  return [
    // --- Alarms & Timers (6) ---
    toolSpec(
      'phone_alarms_list',
      'List alarms and countdown timers set by Persona on this phone, including scheduled, countdown, and paused timers.',
      'phone_native_alarms',
      objSchema(),
      [],
      [SYSCAP_REMINDER_AGENT],
      true,
      false
    ),
    toolSpec(
      'phone_alarm_create',
      'Set a Persona alarm for HH:mm, optional repeated weekdays, or one ISO date and time with a timezone. Requires approval on the phone. The device notification policy controls its ring.',
      'phone_native_alarms',
      objSchema(
        makePayload(
          ['time', 'repeat', 'label'],
          [
            stringProp('HH:mm or ISO 8601 time with timezone.'),
            makePayload(['type', 'items', 'maxItems'], ['array', makePayload(['type', 'enum'], ['string', ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun']]), 7]),
            stringProp('Label shown on this phone.')
          ]
        ),
        ['time']
      ),
      [],
      [SYSCAP_REMINDER_AGENT],
      true,
      true
    ),
    toolSpec(
      'phone_timer_start',
      'Start a Persona countdown after approval on this phone. The device notification policy controls its ring. Returns its ID and scheduled end time.',
      'phone_native_alarms',
      objSchema(
        makePayload(['seconds', 'label'], [integerProp('Timer length in seconds.', 1, 86400), stringProp('Timer label.')]),
        ['seconds']
      ),
      [],
      [SYSCAP_REMINDER_AGENT],
      true,
      true
    ),
    toolSpec(
      'phone_alarm_cancel',
      'Cancel a previously listed Persona alarm or timer with approval on this phone.',
      'phone_native_alarms',
      objSchema(makePayload(['id'], [stringProp('ID returned by phone_alarms_list.')]), ['id']),
      [],
      [SYSCAP_REMINDER_AGENT],
      true,
      true
    ),
    toolSpec(
      'phone_alarm_pause',
      'Pause a running Persona countdown timer (its countdown stops until resumed). Pass its id from phone_alarms_list.',
      'phone_native_alarms',
      objSchema(makePayload(['id'], [stringProp('Timer id from phone_alarms_list.')]), ['id']),
      [],
      [SYSCAP_REMINDER_AGENT],
      true,
      false
    ),
    toolSpec(
      'phone_alarm_resume',
      'Resume a paused Persona countdown timer. Pass its id from phone_alarms_list.',
      'phone_native_alarms',
      objSchema(makePayload(['id'], [stringProp('Timer id from phone_alarms_list.')]), ['id']),
      [],
      [SYSCAP_REMINDER_AGENT],
      true,
      false
    ),

    // --- Contacts (3) ---
    toolSpec(
      'phone_contacts_search',
      "Search the phone's contacts by name, company, job title, email or phone number. Returns up to `limit` people with their name, company, job title, phone numbers (with labels such as mobile/work), email addresses and birthday (yyyy-MM-dd). Use this to look up a colleague's number before calling or drafting a message.",
      'contacts',
      objSchema(
        makePayload(
          ['query', 'limit'],
          [
            stringProp("Text to match against name, company, job title, email or phone number. Matching is case-insensitive and looks for the text anywhere in the field; a phone number matches with or without spaces and dashes. Pass an empty string to get the first contacts in the address book's own order."),
            integerProp('Maximum number of contacts to return, default 10, max 50.', 1, 50)
          ]
        ),
        ['query']
      ),
      [PERM_CONTACTS_READ]
    ),
    toolSpec(
      'phone_contacts_create',
      'Create a contact with at least a name or company. The phone shows the proposed card and requires approval.',
      'contacts',
      objSchema(contactProps(false)),
      [PERM_CONTACTS_READ, PERM_CONTACTS_WRITE],
      [],
      true,
      true
    ),
    toolSpec(
      'phone_contacts_update',
      'Update a contact by its returned id. Append phone/email values by default; populated fields require explicit replace=true. The phone confirms the exact before and after.',
      'contacts',
      objSchema(contactProps(true), ['id']),
      [PERM_CONTACTS_READ, PERM_CONTACTS_WRITE],
      [],
      true,
      true
    ),

    // --- Calendar (4) ---
    toolSpec(
      'phone_calendar_events',
      "List calendar events in a time window. Defaults to the next 7 days starting at 00:00 today. Times are ISO 8601 with a timezone offset (e.g. 2026-10-24T14:00:00+08:00). Returns each event's id, title, start, end, all-day flag, calendar name, location, the first 300 characters of notes and the attendees. Use it to check whether the user is free.",
      'calendar',
      objSchema(
        makePayload(
          ['start', 'end', 'query', 'limit'],
          [
            stringProp('Window start, ISO 8601 (e.g. 2026-10-24T00:00:00+08:00). Default: 00:00 today.'),
            stringProp('Window end, ISO 8601. Default: 7 days after start.'),
            stringProp('Only return events whose title, location or notes contain this text.'),
            integerProp('Maximum number of events to return, default 50, max 200.', 1, 200)
          ]
        )
      ),
      [PERM_CALENDAR_READ]
    ),
    toolSpec(
      'phone_calendar_create_event',
      "Create a calendar event. `start` and `end` are ISO 8601 with a timezone (e.g. 2026-10-24T14:00:00+08:00). For an all-day event pass all_day=true and dates at 00:00. The user must approve the event on the phone before it is saved. Returns the new event's identifier.",
      'calendar',
      objSchema(
        makePayload(
          ['title', 'start', 'end', 'location', 'notes', 'all_day', 'calendar'],
          [
            stringProp('Event title.'),
            stringProp('Start time, ISO 8601 with a timezone.'),
            stringProp('End time, ISO 8601 with a timezone. Must be after start.'),
            stringProp('Optional location.'),
            stringProp('Optional notes.'),
            booleanProp('Mark the event as all-day. Default false.'),
            stringProp('Calendar name (title) to put the event in. Default: the default calendar for new events.')
          ]
        ),
        ['title', 'start', 'end']
      ),
      [PERM_CALENDAR_READ, PERM_CALENDAR_WRITE],
      [],
      false,
      true
    ),
    toolSpec(
      'phone_calendar_update_event',
      'Change or reschedule a calendar event with phone approval. A new start without an end keeps duration. For recurring events, pass occurrence_start and span ("this" or "future") to update only that occurrence or future occurrences without silently changing the entire series.',
      'calendar',
      objSchema(calendarChangeProps(false), ['id']),
      [PERM_CALENDAR_READ, PERM_CALENDAR_WRITE],
      [],
      true,
      true
    ),
    toolSpec(
      'phone_calendar_delete_event',
      'Delete a calendar event after phone approval. For recurring events, pass occurrence_start and span ("this" or "future") to cancel only that occurrence or future occurrences.',
      'calendar',
      objSchema(calendarChangeProps(true), ['id']),
      [PERM_CALENDAR_READ, PERM_CALENDAR_WRITE],
      [],
      true,
      true
    ),

    // --- Location (2) ---
    toolSpec(
      'phone_location_search',
      'Find places by name or address, returning candidate names, addresses and coordinates. Does not request or disclose the current phone location.',
      'location',
      objSchema(
        makePayload(
          ['query', 'limit'],
          [stringProp('Place name or address.'), integerProp('Maximum candidates; default 5, maximum 10.', 1, 10)]
        ),
        ['query']
      ),
      [],
      [SYSCAP_GEOCODER]
    ),
    toolSpec(
      'phone_location_current',
      "Get the phone's current location. Returns latitude, longitude, horizontal accuracy in meters, altitude, the reverse-geocoded address (country, province, city, district, street, formatted address), the device timezone and the timestamp of the fix (ISO 8601). Waits at most 15 seconds for a fix. Only call this when the user asks something that needs their location.",
      'location',
      objSchema(),
      [PERM_LOCATION],
      [],
      true,
      false
    ),

    // --- Device (1) ---
    toolSpec(
      'phone_device_info',
      "Describe the HarmonyOS phone: model identifier and name, HarmonyOS version, battery percentage and charging state, free and total storage in bytes, current network type (wifi/cellular/wired/offline), timezone and locale, app version/build/channel, plus \"build\" metadata and \"runtime\" hub diagnostics (hub_host, hub_version, hub_connection, launched_at). Cheap and safe to call when you need context about the device.",
      'device',
      objSchema()
    ),

    // --- Clipboard (2) ---
    toolSpec(
      'phone_clipboard_get',
      'Read the phone\'s clipboard as text. The system may ask the user to allow clipboard access. Returns "text" and its character count, or text: null when the clipboard is empty or holds something that is not text.',
      'clipboard',
      objSchema(),
      [PERM_PASTEBOARD_READ],
      [],
      true,
      false
    ),
    toolSpec(
      'phone_clipboard_set',
      'Replace the phone\'s clipboard with the given text, for example a link or a draft the user asked for. Overwrites whatever was there.',
      'clipboard',
      objSchema(makePayload(['text'], [stringProp('Text to place on the clipboard.')]), ['text']),
      [],
      [],
      true,
      true
    ),

    // --- Health & Workouts (9) ---
    toolSpec(
      'phone_health_summary',
      'Summarize the user\'s health data per day from Huawei Health Service Kit. Supported metrics: steps, distance (meters), active_energy (kcal), heart_rate (bpm average/min/max), resting_heart_rate (bpm), sleep (hours asleep), and weight (kg). Defaults to steps over the last 7 days. Serves the on-device snapshot when locked ("source": "snapshot" with "as_of") or device_locked if none exists.',
      'health',
      objSchema(
        makePayload(
          ['metrics', 'days'],
          [
            arrayProp('Metrics to summarize. Default ["steps"].', stringProp('One metric.', HEALTH_SUMMARY_METRICS)),
            integerProp('How many days back from today, default 7, max 90.', 1, 90)
          ]
        )
      ),
      [],
      [SYSCAP_HEALTH_STORE]
    ),
    toolSpec(
      'phone_health_write_sample',
      'Save one health sample the user gave you to Huawei Health: steps (whole number), distance (meters), active_energy (kcal), weight (kg), or sleep (period asleep from start to end). Requires explicit user approval on the phone before saving. One sample per call.',
      'health',
      objSchema(
        makePayload(
          ['metric', 'value', 'start', 'end'],
          [
            stringProp('What to save.', HEALTH_WRITE_METRICS),
            numberProp('The amount: steps as whole number, distance in meters, active_energy in kcal, weight in kg. Not used for sleep.'),
            stringProp('When, ISO 8601 with timezone.'),
            stringProp('End of the period, ISO 8601 with timezone. Required for sleep; defaults to start; not used for weight.')
          ]
        ),
        ['metric', 'start']
      ),
      [],
      [SYSCAP_HEALTH_STORE],
      true,
      true
    ),
    toolSpec(
      'phone_health_types',
      'List the health data types this HarmonyOS phone can read from Huawei Health Service Kit, with each type name, identifier, kind, unit, and authorization access status.',
      'health',
      objSchema(
        makePayload(['kind'], [stringProp('Only types of this kind, for example quantity, category, workout, correlation or activity_summary.')])
      ),
      [],
      [SYSCAP_HEALTH_STORE]
    ),
    toolSpec(
      'phone_health_samples',
      'Read individual health samples of one type in a time window from Huawei Health Service Kit (or on-device watched snapshot when locked), with incremental paging anchor.',
      'health',
      objSchema(
        makePayload(
          ['type', 'start', 'end', 'limit', 'anchor'],
          [
            stringProp('The type name from phone_health_types, for example heart_rate.'),
            stringProp('Window start, ISO 8601 with timezone. Default: 7 days ago.'),
            stringProp('Window end, ISO 8601 with timezone.'),
            integerProp('At most this many samples, default 100, max 500.', 1, 500),
            stringProp('The anchor from the previous answer for this type and window.')
          ]
        ),
        ['type']
      ),
      [],
      [SYSCAP_HEALTH_STORE]
    ),
    toolSpec(
      'phone_health_sources',
      'List the apps and wearable devices that saved health data on this HarmonyOS phone. Answers from watched snapshots while locked.',
      'health',
      objSchema(
        makePayload(
          ['type', 'days'],
          [
            stringProp('Only this type (a name from phone_health_types).'),
            integerProp('How many days back to look, default 30, max 3650.', 1, 3650)
          ]
        )
      ),
      [],
      [SYSCAP_HEALTH_STORE]
    ),
    toolSpec(
      'phone_health_request_access',
      'Ask the user on the phone to allow reading the given health types (names from phone_health_types, or ["all"]). Requires Persona open on screen.',
      'health',
      objSchema(
        makePayload(['types'], [arrayProp('Type names from phone_health_types, or ["all"].', stringProp('One type name.'))]),
        ['types']
      ),
      [],
      [SYSCAP_HEALTH_STORE],
      true,
      false
    ),
    toolSpec(
      'phone_health_watch',
      'Keep an on-device snapshot of the given health types current in LocalStore so phone_health_samples and phone_health_sources can still answer while locked or backgrounded (last 7 days, max 2000 samples/type, max 40 types). stop: true stops watching and deletes snapshots.',
      'health',
      objSchema(
        makePayload(
          ['types', 'stop'],
          [
            arrayProp('Type names from phone_health_types.', stringProp('One type name.')),
            booleanProp('Stop watching these types instead. Default false.')
          ]
        ),
        ['types']
      ),
      [],
      [SYSCAP_HEALTH_STORE]
    ),
    toolSpec(
      'phone_workouts_recent',
      'List recent workouts from Huawei Health, newest first: id, activity, source, start, end, duration (seconds), distance (meters), energy (kcal), elevation_gain (meters), heart_rate_avg, heart_rate_max, and pace (seconds per km).',
      'health',
      objSchema(
        makePayload(
          ['days', 'activity', 'limit'],
          [
            integerProp('How many days back from now, default 30, max 365.', 1, 365),
            stringProp('Only this activity; all activities when absent.', WORKOUT_ACTIVITY_NAMES),
            integerProp('At most this many workouts, default 20, max 50.', 1, 50)
          ]
        )
      ),
      [],
      [SYSCAP_HEALTH_STORE]
    ),
    toolSpec(
      'phone_workout_detail',
      'Read one workout from Huawei Health by its id (from phone_workouts_recent), including per-kilometre splits and per-minute average heart rate.',
      'health',
      objSchema(makePayload(['id'], [stringProp('The workout id.')]), ['id']),
      [],
      [SYSCAP_HEALTH_STORE]
    ),

    // --- Photos (2) ---
    toolSpec(
      'phone_photos_recent',
      'List recent photos and videos from the HarmonyOS photo library, newest first. Returns id, created (ISO 8601), type (image/video), width, height, favorite, subtypes, and duration_seconds for videos. Pass an id to phone_photo_get or phone_vision_ocr.',
      'photos',
      objSchema(
        makePayload(
          ['limit', 'days', 'screenshots_only'],
          [
            integerProp('Maximum number of assets, default 20, max 100.', 1, 100),
            integerProp('Only assets from the last N days. Default: no limit.', 1, 3650),
            booleanProp('Only screenshots. Default false.')
          ]
        )
      ),
      [PERM_PHOTOS_READ],
      [SYSCAP_PHOTOS]
    ),
    toolSpec(
      'phone_photo_get',
      'Get one photo as a bounded JPEG image (max_size default 1280, max 2048, quality 0.7) plus metadata. Pass the id from phone_photos_recent.',
      'photos',
      objSchema(
        makePayload(
          ['id', 'max_size'],
          [
            stringProp('Photo asset identifier (URI) from phone_photos_recent.'),
            integerProp('Longest edge in pixels, default 1280, max 2048.', 256, 2048)
          ]
        ),
        ['id']
      ),
      [PERM_PHOTOS_READ],
      [SYSCAP_PHOTOS]
    ),

    // --- Maps (3) ---
    toolSpec(
      'phone_maps_search_nearby',
      'Search places near the user (or near the given latitude/longitude) with Huawei Map Kit. Returns each place name, address, latitude, longitude, distance_meters, category, phone, and url, nearest first.',
      'location',
      objSchema(
        makePayload(
          ['query', 'latitude', 'longitude', 'radius_meters', 'limit'],
          [
            stringProp('What to look for, e.g. quiet cafe.'),
            numberProp("Search center latitude. Default: the phone's current location."),
            numberProp("Search center longitude. Default: the phone's current location."),
            integerProp('How far around the center to look in meters, default 1500, 100-50000.', 100, 50000),
            integerProp('Maximum number of places, default 8, max 20.', 1, 20)
          ]
        ),
        ['query']
      ),
      [],
      [SYSCAP_MAP_CORE]
    ),
    toolSpec(
      'phone_maps_navigate',
      'Open directions to a destination in Petal Maps with a transport mode (driving, walking or transit). Navigation runs in Petal Maps, not inside Persona. Persona must be open on the phone.',
      'location',
      objSchema(
        makePayload(
          ['latitude', 'longitude', 'name', 'mode'],
          [
            numberProp('Destination latitude.'),
            numberProp('Destination longitude.'),
            stringProp('Destination name shown in Maps.'),
            stringProp('driving (default), walking or transit.', ['driving', 'walking', 'transit'])
          ]
        ),
        ['latitude', 'longitude']
      ),
      [],
      [SYSCAP_MAP_CORE],
      true,
      false
    ),
    toolSpec(
      'phone_maps_route',
      'Work out a route to a place with Huawei Map Kit without opening Maps: returns distance_meters, expected_seconds, optional route_name, and simplified route line points rendered inline in chat.',
      'location',
      objSchema(
        makePayload(
          ['latitude', 'longitude', 'name', 'mode', 'from_latitude', 'from_longitude'],
          [
            numberProp('Destination latitude.'),
            numberProp('Destination longitude.'),
            stringProp('Destination name.'),
            stringProp('driving (default), walking or transit.', ['driving', 'walking', 'transit']),
            numberProp("Start latitude. Default: the phone's current location."),
            numberProp("Start longitude. Default: the phone's current location.")
          ]
        ),
        ['latitude', 'longitude']
      ),
      [],
      [SYSCAP_MAP_CORE]
    ),

    // --- Notifications (1) ---
    toolSpec(
      'phone_notify',
      'Post a local notification on the phone, immediately or after delay_seconds. Supports bounded title/body and an optional deep link URL.',
      'notifications',
      objSchema(
        makePayload(
          ['title', 'body', 'delay_seconds', 'url'],
          [
            stringProp('Notification title, short (max 256 chars).'),
            stringProp('Notification body (max 2048 chars).'),
            integerProp('Seconds from now to deliver it. Default 0 (immediately), max 86400.', 0, 86400),
            stringProp('Optional persona:// or https:// deep link opened when tapped.')
          ]
        ),
        ['title', 'body']
      ),
      [],
      [],
      false,
      false
    ),

    // --- Media (4) ---
    toolSpec(
      'phone_media_play',
      'Search or resume music playback on the phone via HarmonyOS AVSession / system music handoff. Returns what was queued or opened and current playback status.',
      'media',
      objSchema(
        makePayload(
          ['query', 'kind'],
          [
            stringProp('What to play, e.g. a song and artist, an album, or a mood.'),
            stringProp('song (default), album or playlist.', ['song', 'album', 'playlist'])
          ]
        ),
        ['query']
      ),
      [],
      [SYSCAP_ABILITY_RUNTIME],
      true,
      false
    ),
    toolSpec(
      'phone_media_control',
      'Control active media playback on the phone via HarmonyOS AVSessionKit: play, pause, next, previous, or status.',
      'media',
      objSchema(
        makePayload(['action'], [stringProp('play, pause, next, previous or status.', ['play', 'pause', 'next', 'previous', 'status'])]),
        ['action']
      ),
      [],
      [SYSCAP_AVSESSION_MANAGER]
    ),
    toolSpec(
      'phone_media_open',
      'Open a search in Spotify, YouTube, or Huawei Music on the phone. Only opens the search page; nothing plays automatically. Persona must be open on screen.',
      'media',
      objSchema(
        makePayload(
          ['service', 'query'],
          [
            stringProp('spotify, youtube or huawei_music.', ['spotify', 'youtube', 'huawei_music']),
            stringProp('What to search for.')
          ]
        ),
        ['service', 'query']
      ),
      [],
      [SYSCAP_ABILITY_RUNTIME],
      true,
      false
    ),
    toolSpec(
      'phone_music_snapshot',
      'Read a snapshot of the phone\'s active media player via HarmonyOS AVSession controller metadata (now_playing title, artist, album, state, position_ms, duration_ms). Read-only.',
      'media',
      objSchema(
        makePayload(
          ['recent_limit', 'playlist_limit'],
          [
            integerProp('How many recently played songs, 1 to 50; default 20.', 1, 50),
            integerProp('How many library playlists, 1 to 50; default 25.', 1, 50)
          ]
        )
      ),
      [],
      [SYSCAP_AVSESSION_MANAGER]
    ),

    // --- Calls & Messages (2) ---
    toolSpec(
      'phone_call_start',
      'Hand a phone number to the HarmonyOS dialer screen after explicit user approval on the phone. Persona never dials silently without confirmation and cannot read call history.',
      'calls',
      objSchema(
        makePayload(
          ['number', 'kind', 'name'],
          [
            stringProp('Phone number to call (digits, +, spaces and dashes allowed).'),
            stringProp('phone (default), facetime or facetime_audio.', ['phone', 'facetime', 'facetime_audio']),
            stringProp('Who is being called, shown on the approval card.')
          ]
        ),
        ['number']
      ),
      [],
      [SYSCAP_TELEPHONY_CALL],
      true,
      true
    ),
    toolSpec(
      'phone_messages_compose',
      'Open the HarmonyOS Messages composer prefilled with recipients and text after explicit user approval on the phone. The user reviews and taps Send themselves; Persona never sends silently and cannot read SMS history.',
      'messages',
      objSchema(
        makePayload(
          ['recipients', 'body'],
          [
            arrayProp('Phone numbers or email addresses, 1 to 20.', stringProp('A phone number or email address.'), 20),
            stringProp('The message text.')
          ]
        ),
        ['recipients', 'body']
      ),
      [],
      [SYSCAP_TELEPHONY_CALL],
      true,
      true
    ),

    // --- HarmonyOS On-Device Vision Intelligence (2) ---
    toolSpec(
      'phone_vision_ocr',
      'Run zero-upload on-device optical character recognition (CoreVisionKit textRecognition) on a local photo or attachment URI and return structured text blocks and lines without uploading raw pixels.',
      'vision',
      objSchema(
        makePayload(
          ['uri', 'photo_id', 'max_size'],
          [
            stringProp('Local file or media URI to scan on-device.'),
            stringProp('Photo id (URI) returned by phone_photos_recent.'),
            integerProp('Maximum decode dimension in pixels, default 2048, 256-4096.', 256, 4096)
          ]
        )
      ),
      [],
      [SYSCAP_VISION_OCR],
      true,
      false
    ),
    toolSpec(
      'phone_document_scan',
      'Scan multi-page documents on-device using HarmonyOS VisionKit DocumentScanner and optionally extract structured OCR text per page without uploading raw scans.',
      'vision',
      objSchema(
        makePayload(
          ['max_pages', 'doc_type', 'run_ocr', 'uris'],
          [
            integerProp('Maximum number of pages to capture or process, default 5, max 20.', 1, 20),
            stringProp('doc (default) or sheet.', ['doc', 'sheet']),
            booleanProp('Run on-device CoreVisionKit OCR over each scanned page. Default true.'),
            arrayProp('Optional local scanned image URIs to process directly through on-device document OCR.', stringProp('Local image URI.'), 20)
          ]
        )
      ),
      [],
      [SYSCAP_VISION_DOCSCAN],
      true,
      false
    )
  ];
}

// ---------- Validation & Projection Helpers ----------

export interface ValidatedHealthSample {
  metric: string;
  value: number | undefined;
  unit: string;
  startMs: number;
  endMs: number;
  startIso: string;
  endIso: string;
}

export function parseStrictIsoDate(raw: string): number {
  const trimmed = raw.trim();
  if (!trimmed || !/(Z|[+-][0-9]{2}:[0-9]{2})$/i.test(trimmed)) {
    throw new Error('ISO 8601 time must include a timezone.');
  }
  const parsed = Date.parse(trimmed);
  if (!Number.isFinite(parsed)) {
    throw new Error('The time is not valid ISO 8601.');
  }
  return parsed;
}

export function formatDayKey(epochMs: number): string {
  const d = new Date(epochMs);
  const y = String(d.getFullYear());
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return y + '-' + m + '-' + day;
}

export function validateHealthWriteSample(args: Record<string, Object>, nowMs: number = Date.now()): ValidatedHealthSample {
  const metric = typeof args['metric'] === 'string' ? (args['metric'] as string).trim() : '';
  if (!HEALTH_WRITE_METRICS.includes(metric)) {
    throw new Error('metric must be one of ' + HEALTH_WRITE_METRICS.join(', '));
  }
  const startRaw = typeof args['start'] === 'string' ? (args['start'] as string).trim() : '';
  if (!startRaw) {
    throw new Error('start is required (ISO 8601 with a timezone)');
  }
  const startMs = parseStrictIsoDate(startRaw);
  const endRaw = typeof args['end'] === 'string' ? (args['end'] as string).trim() : '';
  const endMs = metric === 'weight' ? startMs : (endRaw ? parseStrictIsoDate(endRaw) : startMs);
  if (endMs < startMs) {
    throw new Error('end must not be before start');
  }
  if (endMs > nowMs + 60000) {
    throw new Error('a sample cannot be in the future');
  }
  if (endMs - startMs > 24 * 3600 * 1000) {
    throw new Error('one sample covers 24 hours at most');
  }
  let value: number | undefined = undefined;
  if (metric === 'sleep') {
    if (endMs <= startMs) {
      throw new Error('sleep needs an end after its start');
    }
  } else {
    const rawVal = args['value'];
    if (typeof rawVal !== 'number' || !Number.isFinite(rawVal)) {
      throw new Error('value is required: a number in ' + (HEALTH_WRITE_UNITS[metric] || ''));
    }
    const rounded = Math.round(rawVal * 100) / 100;
    if (rounded <= 0) {
      throw new Error('value must be above 0');
    }
    if (metric === 'steps' && rounded !== Math.round(rounded)) {
      throw new Error('steps must be a whole number');
    }
    const limit = HEALTH_WRITE_LIMITS[metric];
    if (typeof limit === 'number' && rounded > limit) {
      throw new Error(String(rounded) + ' ' + (HEALTH_WRITE_UNITS[metric] || '') + ' exceeds single-sample limit (' + String(limit) + ')');
    }
    value = rounded;
  }
  return {
    metric: metric,
    value: value,
    unit: HEALTH_WRITE_UNITS[metric] || '',
    startMs: startMs,
    endMs: endMs,
    startIso: new Date(startMs).toISOString(),
    endIso: new Date(endMs).toISOString()
  };
}

export interface HealthSummarySnapshot {
  asOfMs: number;
  windowDays: number;
  metrics: string[];
  rows: Record<string, Record<string, Object>>;
}

export function buildLockedHealthSummaryResponse(
  snapshot: HealthSummarySnapshot | undefined,
  requestedMetrics: string[],
  days: number,
  nowMs: number = Date.now()
): Record<string, Object> | undefined {
  if (!snapshot || !Number.isFinite(snapshot.asOfMs)) return undefined;
  if (nowMs - snapshot.asOfMs > HEALTH_SNAPSHOT_MAX_AGE_MS || snapshot.asOfMs > nowMs + 60000) {
    return undefined;
  }
  const endDate = new Date(snapshot.asOfMs);
  const startDate = new Date(endDate.getFullYear(), endDate.getMonth(), endDate.getDate() - (Math.max(1, days) - 1));
  const firstDay = formatDayKey(startDate.getTime());
  const lastDay = formatDayKey(endDate.getTime());

  const dayKeys = Object.keys(snapshot.rows).filter((day: string) => day >= firstDay && day <= lastDay).sort();
  const dataRows: Record<string, Object>[] = [];
  for (const day of dayKeys) {
    const sourceRow = snapshot.rows[day];
    if (!sourceRow) continue;
    const outRow: Record<string, Object> = {};
    let kept = 0;
    for (const metric of requestedMetrics) {
      if (sourceRow[metric] !== undefined) {
        outRow[metric] = sourceRow[metric];
        kept++;
      }
    }
    if (kept > 0) {
      outRow['date'] = day;
      if (day === lastDay) outRow['partial'] = true;
      dataRows.push(outRow);
    }
  }
  if (dataRows.length === 0) return undefined;
  return makePayload(
    ['start', 'end', 'days', 'metrics', 'data', 'source', 'as_of'],
    [
      startDate.toISOString(),
      endDate.toISOString(),
      days,
      requestedMetrics,
      dataRows,
      'snapshot',
      endDate.toISOString()
    ]
  );
}

export interface WorkoutDistanceSample {
  startMs: number;
  endMs: number;
  meters: number;
}

export interface WorkoutSplitRow {
  km: number;
  seconds: number;
}

export interface WorkoutHeartRateSample {
  timestampMs: number;
  bpm: number;
}

export interface WorkoutHeartRateMinute {
  minute: number;
  bpm: number;
}

export function computeWorkoutSplits(
  samples: WorkoutDistanceSample[],
  startMs: number,
  endMs: number,
  maxSplits: number = 1000
): WorkoutSplitRow[] {
  const sorted = samples.slice().sort((a: WorkoutDistanceSample, b: WorkoutDistanceSample) => a.startMs - b.startMs);
  const splits: WorkoutSplitRow[] = [];
  let covered = 0;
  let markMs = startMs;
  for (const s of sorted) {
    if (!(s.meters > 0)) continue;
    if (s.startMs < startMs || s.endMs < s.startMs || s.endMs > endMs) return [];
    const before = covered;
    covered += s.meters;
    while (splits.length < maxSplits && covered >= (splits.length + 1) * 1000) {
      const share = ((splits.length + 1) * 1000 - before) / s.meters;
      const atMs = Math.max(markMs, s.startMs + (s.endMs - s.startMs) * share);
      const seconds = Math.round(((atMs - markMs) / 1000) * 10) / 10;
      if (seconds < 1) return [];
      splits.push({ km: splits.length + 1, seconds: seconds });
      markMs = atMs;
    }
  }
  return splits;
}

export function computeWorkoutHeartRates(
  samples: WorkoutHeartRateSample[],
  startMs: number,
  endMs: number
): WorkoutHeartRateMinute[] {
  const maxMinute = Math.max(0, Math.floor((endMs - startMs) / 60000));
  const sums: Map<number, number> = new Map();
  const counts: Map<number, number> = new Map();
  for (const s of samples) {
    if (!Number.isFinite(s.bpm) || s.bpm <= 0 || s.bpm > 300) continue;
    const minute = Math.floor((s.timestampMs - startMs) / 60000);
    if (minute < 0 || minute > maxMinute) continue;
    sums.set(minute, (sums.get(minute) || 0) + s.bpm);
    counts.set(minute, (counts.get(minute) || 0) + 1);
  }
  const minutes = Array.from(sums.keys()).sort((a: number, b: number) => a - b);
  return minutes.map((minute: number): WorkoutHeartRateMinute => ({
    minute: minute,
    bpm: Math.round((sums.get(minute) || 0) / Math.max(1, counts.get(minute) || 1))
  }));
}

export function canonicalWorkoutActivity(rawType: string | number): string {
  if (typeof rawType === 'string') {
    const norm = rawType.trim().toLowerCase().replace(/\s+/g, '_');
    if (norm.includes('run')) return 'running';
    if (norm.includes('walk')) return 'walking';
    if (norm.includes('cycl') || norm.includes('bike') || norm.includes('spin')) return 'cycling';
    if (norm.includes('swim')) return 'swimming';
    if (norm.includes('hik') || norm.includes('climb')) return 'hiking';
    if (norm.includes('yoga')) return 'yoga';
    if (norm.includes('strength') || norm.includes('weight')) return 'strength_training';
    if (norm.includes('interval') || norm.includes('hiit')) return 'interval_training';
    return norm || 'workout';
  }
  // Common Huawei Health exerciseSequenceHelper DataType ids
  const code = Math.floor(rawType);
  if (code === 258 || code === 264 || code === 280) return 'running';
  if (code === 257 || code === 281) return 'walking';
  if (code === 259 || code === 265 || code === 271) return 'cycling';
  if (code === 262 || code === 266) return 'swimming';
  if (code === 260 || code === 282) return 'hiking';
  if (code === 274) return 'yoga';
  if (code === 273) return 'strength_training';
  if (code === 275) return 'interval_training';
  return 'workout';
}

export function workoutDisplayName(canonical: string): string {
  switch (canonical) {
    case 'running': return 'Running';
    case 'walking': return 'Walking';
    case 'cycling': return 'Cycling';
    case 'swimming': return 'Swimming';
    case 'hiking': return 'Hiking';
    case 'yoga': return 'Yoga';
    case 'strength_training': return 'Strength training';
    case 'interval_training': return 'Interval training';
    default: return 'Workout';
  }
}

// ---------- Maps Helpers ----------

export interface LatLngPoint {
  latitude: number;
  longitude: number;
}

export interface MapsDestinationArgs {
  latitude: number;
  longitude: number;
  name: string;
  mode: 'driving' | 'walking' | 'transit';
}

export function parseMapsDestination(args: Record<string, Object>): MapsDestinationArgs {
  const lat = args['latitude'];
  const lon = args['longitude'];
  if (typeof lat !== 'number' || !Number.isFinite(lat) || lat < -90 || lat > 90 ||
      typeof lon !== 'number' || !Number.isFinite(lon) || lon < -180 || lon > 180) {
    throw new Error('latitude (-90..90) and longitude (-180..180) are required.');
  }
  const rawMode = typeof args['mode'] === 'string' ? (args['mode'] as string).trim() : 'driving';
  if (rawMode !== 'driving' && rawMode !== 'walking' && rawMode !== 'transit') {
    throw new Error('mode must be driving, walking or transit.');
  }
  const name = typeof args['name'] === 'string' ? (args['name'] as string).trim() : '';
  return { latitude: lat, longitude: lon, name: name, mode: rawMode };
}

export function parseMapsRouteStart(args: Record<string, Object>): LatLngPoint | undefined {
  const hasLat = args['from_latitude'] !== undefined;
  const hasLon = args['from_longitude'] !== undefined;
  if (!hasLat && !hasLon) return undefined;
  const lat = args['from_latitude'];
  const lon = args['from_longitude'];
  if (typeof lat !== 'number' || !Number.isFinite(lat) || lat < -90 || lat > 90 ||
      typeof lon !== 'number' || !Number.isFinite(lon) || lon < -180 || lon > 180) {
    throw new Error('from_latitude (-90..90) and from_longitude (-180..180) go together.');
  }
  return { latitude: lat, longitude: lon };
}

export function haversineMeters(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const rad = Math.PI / 180;
  const dLat = (lat2 - lat1) * rad;
  const dLon = (lon2 - lon1) * rad;
  const a = Math.sin(dLat / 2) * Math.sin(dLat / 2) +
    Math.cos(lat1 * rad) * Math.cos(lat2 * rad) * Math.sin(dLon / 2) * Math.sin(dLon / 2);
  return 2 * 6371000 * Math.atan2(Math.sqrt(a), Math.sqrt(Math.max(0, 1 - a)));
}

export function roundCoordinate5(degrees: number): number {
  return Math.round(degrees * 100000) / 100000;
}

function pointSegmentOffset(q: LatLngPoint, a: LatLngPoint, b: LatLngPoint, scale: number): number {
  const ax = a.longitude * scale;
  const ay = a.latitude;
  const bx = b.longitude * scale;
  const by = b.latitude;
  const qx = q.longitude * scale;
  const qy = q.latitude;
  const dx = bx - ax;
  const dy = by - ay;
  const lenSq = dx * dx + dy * dy;
  if (lenSq <= 0) return Math.hypot(qx - ax, qy - ay);
  const t = Math.max(0, Math.min(1, ((qx - ax) * dx + (qy - ay) * dy) / lenSq));
  return Math.hypot(qx - (ax + t * dx), qy - (ay + t * dy));
}

function douglasPeuckerKeep(points: LatLngPoint[], tolerance: number): LatLngPoint[] {
  const kept: boolean[] = new Array<boolean>(points.length).fill(false);
  kept[0] = true;
  kept[points.length - 1] = true;
  const scale = Math.cos((points[0].latitude * Math.PI) / 180);
  const spans: Array<[number, number]> = [[0, points.length - 1]];
  while (spans.length > 0) {
    const span = spans.pop()!;
    const a = span[0];
    const b = span[1];
    if (b <= a + 1) continue;
    let far = a;
    let farthest = 0;
    for (let i = a + 1; i < b; i++) {
      const d = pointSegmentOffset(points[i], points[a], points[b], scale);
      if (d > farthest) {
        far = i;
        farthest = d;
      }
    }
    if (farthest > tolerance) {
      kept[far] = true;
      spans.push([a, far]);
      spans.push([far, b]);
    }
  }
  const out: LatLngPoint[] = [];
  for (let i = 0; i < points.length; i++) {
    if (kept[i]) out.push(points[i]);
  }
  return out;
}

/** Douglas-Peucker route polyline simplification matching iOS `RouteLine.simplified` (max 48 points, 5 decimals). */
export function simplifyRoutePolyline(points: LatLngPoint[], maxPoints: number = 48): Array<[number, number]> {
  if (points.length === 0) return [];
  let selected = points;
  if (points.length > maxPoints && maxPoints >= 2) {
    let tolerance = 0.00001;
    for (let iter = 0; iter < 30; iter++) {
      const kept = douglasPeuckerKeep(points, tolerance);
      if (kept.length <= maxPoints) {
        selected = kept;
        break;
      }
      tolerance *= 2;
      selected = kept;
    }
  }
  return selected.map((pt: LatLngPoint): [number, number] => [roundCoordinate5(pt.latitude), roundCoordinate5(pt.longitude)]);
}

// ---------- Calls, Messages, Media, Diagnostics Helpers ----------

export interface CallRequestParsed {
  address: string;
  kind: 'phone' | 'facetime' | 'facetime_audio';
  name: string;
}

export function parseCallRequest(args: Record<string, Object>): CallRequestParsed {
  const raw = typeof args['number'] === 'string' ? (args['number'] as string).trim() : '';
  if (!raw) throw new Error('number is required.');
  const rawKind = typeof args['kind'] === 'string' ? (args['kind'] as string).trim() : 'phone';
  if (rawKind !== 'phone' && rawKind !== 'facetime' && rawKind !== 'facetime_audio') {
    throw new Error('kind must be phone, facetime or facetime_audio.');
  }
  let address = '';
  if (rawKind !== 'phone' && raw.includes('@')) {
    if (/\s|\//.test(raw)) throw new Error('"' + raw + '" is not a valid email address.');
    address = raw;
  } else {
    if (!/^[0-9 +\-\(\).*#,;]+$/.test(raw)) {
      throw new Error('"' + raw + '" is not a valid phone number.');
    }
    const kept = raw.replace(/[^0-9+*#,;]/g, '');
    const digitCount = kept.replace(/[^0-9]/g, '').length;
    if (digitCount < 3) {
      throw new Error('"' + raw + '" is not a valid phone number.');
    }
    address = kept;
  }
  const name = typeof args['name'] === 'string' ? (args['name'] as string).trim() : '';
  return { address: address, kind: rawKind, name: name };
}

export interface MessageDraftParsed {
  recipients: string[];
  body: string;
}

export function parseMessageDraft(args: Record<string, Object>): MessageDraftParsed {
  const rawRecipients = args['recipients'];
  if (!Array.isArray(rawRecipients)) {
    throw new Error('recipients must be a list of phone numbers or email addresses.');
  }
  const recipients: string[] = [];
  for (const item of rawRecipients as Object[]) {
    if (typeof item !== 'string') continue;
    const trimmed = item.trim();
    if (!trimmed) continue;
    if (!trimmed.includes('@') && trimmed.replace(/[^0-9]/g, '').length < 3) {
      throw new Error('"' + trimmed + '" is not a valid phone number or email address.');
    }
    recipients.push(trimmed);
  }
  if (recipients.length === 0 || recipients.length > 20) {
    throw new Error('pass 1-20 recipients.');
  }
  const rawBody = typeof args['body'] === 'string' ? (args['body'] as string) : '';
  if (!rawBody.trim() || rawBody.length > 4000) {
    throw new Error('body is required (1-4000 chars).');
  }
  return { recipients: recipients, body: rawBody };
}

export function mediaSearchUrl(service: string, query: string): string {
  const term = encodeURIComponent(query.trim());
  if (service === 'spotify') return 'https://open.spotify.com/search/' + term;
  if (service === 'youtube') return 'https://www.youtube.com/results?search_query=' + term;
  if (service === 'huawei_music') return 'https://music.huawei.com/search?q=' + term;
  return '';
}

/** Extract `host[:port]` safely without leaking tokens, paths, or query parameters (matching iOS `AppDebugInfo.host`). */
export function sanitizeHubHost(rawUrl: string): string {
  const trimmed = (rawUrl || '').trim();
  if (!trimmed) return '';
  const withoutScheme = trimmed.replace(/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//, '');
  const authority = withoutScheme.split(/[/?#]/)[0] || '';
  const atIndex = authority.lastIndexOf('@');
  const hostPort = atIndex >= 0 ? authority.slice(atIndex + 1) : authority;
  return hostPort.trim();
}

export interface DeviceDiagnosticsInput {
  bundleId: string;
  configuration: string;
  hubUrl: string;
  hubVersion: string;
  hubConnection: string;
  launchedAtIso: string;
  toolCount: number;
  platformVersion?: string;
}

export interface DeviceDiagnosticsBundle {
  build: Record<string, Object>;
  runtime: Record<string, Object>;
}

export interface TimeWindowChunk {
  startMs: number;
  endMs: number;
}

/**
 * Split `[startMs, endMs]` into contiguous windows of at most `maxSpanDays` days
 * so Health Service Kit `ExerciseSequenceReadRequest` / `HealthSequenceReadRequest`
 * never exceed the SDK 31-day single-query cap.
 */
export function chunkTimeWindows(startMs: number, endMs: number, maxSpanDays: number = 30): TimeWindowChunk[] {
  if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs <= startMs) return [];
  const spanMs = Math.max(1, Math.min(31, Math.floor(maxSpanDays))) * 86400000;
  const chunks: TimeWindowChunk[] = [];
  let cursor = startMs;
  while (cursor < endMs) {
    const next = Math.min(endMs, cursor + spanMs);
    chunks.push({ startMs: cursor, endMs: next });
    cursor = next;
  }
  return chunks;
}

/**
 * Strictly validate a photo or OCR image URI to block path traversal (`..`), control characters,
 * and arbitrary app-sandbox database/secret file reads.
 */
export function isAllowedPhotoOrVisionUri(rawUri: string, allowAppCacheImages: boolean = false): boolean {
  const uri = (rawUri || '').trim();
  if (!uri || uri.length > 2048) return false;
  if (/[\u0000-\u001f\u007f]/.test(uri)) return false;
  if (uri.includes('..') || uri.includes('\\')) return false;
  let decoded = uri;
  try {
    decoded = decodeURIComponent(uri);
  } catch (_) {
    return false;
  }
  if (decoded.includes('..') || decoded.includes('\\') || /[\u0000-\u001f\u007f]/.test(decoded)) return false;
  const lower = decoded.toLowerCase();
  if (lower.startsWith('file://media/photo/') || lower.startsWith('datashare:///media/photo/')) {
    return true;
  }
  if (allowAppCacheImages) {
    const hasImageExt = /\.(png|jpe?g|webp|heic|heif|bmp|gif)$/i.test(lower);
    if (!hasImageExt) return false;
    if (lower.startsWith('file://scan/') || lower.startsWith('file://docs/') || lower.includes('/cache/') || lower.includes('/temp/') || lower.includes('/scan')) {
      return true;
    }
  }
  return false;
}

export function buildDeviceDiagnostics(input: DeviceDiagnosticsInput): DeviceDiagnosticsBundle {
  const build: Record<string, Object> = {};
  if (input.bundleId) build['bundle_id'] = input.bundleId;
  if (input.configuration) build['configuration'] = input.configuration;
  if (input.platformVersion) build['sdk_version'] = input.platformVersion;

  const runtime: Record<string, Object> = {};
  const host = sanitizeHubHost(input.hubUrl);
  if (host) runtime['hub_host'] = host;
  if (input.hubVersion) runtime['hub_version'] = input.hubVersion;
  if (input.hubConnection) runtime['hub_connection'] = input.hubConnection;
  if (input.launchedAtIso) runtime['launched_at'] = input.launchedAtIso;
  runtime['registered_tools'] = input.toolCount;

  return { build: build, runtime: runtime };
}
