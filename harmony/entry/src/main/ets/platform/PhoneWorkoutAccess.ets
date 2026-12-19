import type { common } from '@kit.AbilityKit';
import { healthStore } from '@kit.HealthServiceKit';

export class WorkoutAccessResult {
  state: string = '';
  code: number = 0;
  constructor(state: string, code: number = 0) { this.state = state; this.code = code; }
}

let initializedContext: common.Context | undefined = undefined;

function workoutErrorCode(error: Object | null | undefined): number {
  if (!error || typeof error !== 'object') return 0;
  const code = (error as Record<string, Object>)['code'];
  return typeof code === 'number' && Number.isFinite(code) ? code : 0;
}

export async function workoutAccess(context?: common.Context): Promise<WorkoutAccessResult> {
  try {
    if (!canIUse('SystemCapability.Health.HealthStore')) return new WorkoutAccessResult('unavailable');
    // Use the static Kit import rewritten by ets-loader to @hms.health.store; dynamic import('@kit.*') is not transformed.
    const workout = healthStore.exerciseSequenceHelper?.DATA_TYPE;
    if (!workout || typeof workout.id !== 'number') return new WorkoutAccessResult('unknown');
    if (context && initializedContext !== context && typeof healthStore.init === 'function') {
      await healthStore.init(context);
      initializedContext = context;
    }
    const request: healthStore.AuthorizationRequest = { readDataTypes: [workout], writeDataTypes: [] };
    const result = await healthStore.getAuthorizations(request);
    const readTypes = result?.readDataTypes;
    if (!Array.isArray(readTypes)) return new WorkoutAccessResult('unknown');
    const granted = readTypes.some((type: healthStore.DataType) => !!type && type.id === workout.id);
    return new WorkoutAccessResult(granted ? 'granted' : 'not_granted');
  } catch (error) {
    return new WorkoutAccessResult('unknown', workoutErrorCode(error as Object | null | undefined));
  }
}

export async function requestWorkoutAccess(context?: common.UIAbilityContext): Promise<WorkoutAccessResult> {
  if (!context) return new WorkoutAccessResult('unavailable');
  try {
    if (!canIUse('SystemCapability.Health.HealthStore')) return new WorkoutAccessResult('unavailable');
    const workout = healthStore.exerciseSequenceHelper?.DATA_TYPE;
    const hr = healthStore.samplePointHelper?.heartRate?.DATA_TYPE;
    if (!workout || typeof workout.id !== 'number') return new WorkoutAccessResult('unknown');
    if (initializedContext !== context && typeof healthStore.init === 'function') {
      await healthStore.init(context);
      initializedContext = context;
    }
    const readTypes: healthStore.DataType[] = [workout];
    if (hr && typeof hr.id === 'number') readTypes.push(hr);
    const request: healthStore.AuthorizationRequest = { readDataTypes: readTypes, writeDataTypes: [] };
    const result = await healthStore.requestAuthorizations(context, request);
    const grantedTypes = result?.readDataTypes;
    if (!Array.isArray(grantedTypes)) return new WorkoutAccessResult('unknown');
    const granted = grantedTypes.some((type: healthStore.DataType) => !!type && type.id === workout.id);
    return new WorkoutAccessResult(granted ? 'granted' : 'not_granted');
  } catch (error) {
    return new WorkoutAccessResult('unknown', workoutErrorCode(error as Object | null | undefined));
  }
}
