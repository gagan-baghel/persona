import { ClientModel } from './ClientModel';
import { MachineSubscriptionUsage, SubscriptionAccount } from './MachineSubscriptionUsage';
import { Wire } from './Wire';
import { HttpFailure } from '../platform/HubTransport';
import {
  evaluateResourcesTodaySummary,
  buildResourcesTodayCurve,
  parseUsageHoursResponse
} from '../core/TokenUsage';
import type {
  ResourcesTodayCurve,
  ResourcesTodaySummary,
  UsageHoursResponse
} from '../core/TokenUsage';
import {
  computeResourcesFleetSummary,
  createDemoResourcesSnapshot,
  parseMetricsMachines,
  parseResourcesQuotaAccounts,
  selectTightestQuotaSummary
} from '../core/ResourcesCore';
import type {
  ResourcesFleetMachineInput,
  ResourcesFleetSummary,
  ResourcesQuotaTileSummary,
  ResourcesSection
} from '../core/ResourcesCore';

@ObservedV2
export class ResourcesModel {
  @Trace section: ResourcesSection = 'usage';
  @Trace loading: boolean = false;
  @Trace quotaLoaded: boolean = false;
  @Trace quotaError: boolean = false;
  @Trace todaySummary: ResourcesTodaySummary = evaluateResourcesTodaySummary(null, 0);
  @Trace todayCurve: ResourcesTodayCurve | null = null;
  @Trace fleetSummary: ResourcesFleetSummary = computeResourcesFleetSummary([]);
  @Trace fleetMachines: ResourcesFleetMachineInput[] = [];
  @Trace subscriptions: MachineSubscriptionUsage = new MachineSubscriptionUsage();
  @Trace tightestQuota: ResourcesQuotaTileSummary | null = null;
  @Trace lastUpdatedMs: number = 0;

  private loadRevision: number = 0;
  private quotaRevision: number = 0;
  private loadedScope: string = '';

  setSection(next: ResourcesSection): void {
    this.section = next;
  }

  reset(): void {
    this.loadRevision++;
    this.quotaRevision++;
    this.subscriptions.cancel();
    this.subscriptions = new MachineSubscriptionUsage();
    this.loadedScope = '';
    this.loading = false;
    this.quotaLoaded = false;
    this.quotaError = false;
    this.todaySummary = evaluateResourcesTodaySummary(null, 0);
    this.todayCurve = null;
    this.fleetSummary = computeResourcesFleetSummary([]);
    this.fleetMachines = [];
    this.tightestQuota = null;
    this.lastUpdatedMs = 0;
  }

  private seedMachinesFromClient(client: ClientModel): ResourcesFleetMachineInput[] {
    const rows = client.directoryReady && client.directoryMachines.length > 0
      ? client.directoryMachines
      : client.machines;
    const out: ResourcesFleetMachineInput[] = [];
    for (const row of rows) {
      if (!row.id) continue;
      const d = row.data();
      const online = Wire.has(d, 'online') ? Wire.bool(d, 'online') : row.state !== 'offline';
      out.push({
        id: row.id,
        name: row.title || row.id,
        online,
        cpuPercent: Math.max(0, Math.min(100, Wire.number(d, 'cpu_percent', 0))),
        cores: Math.max(1, Wire.number(d, 'cores', 1)),
        memoryUsedBytes: Math.max(0, Wire.number(d, 'memory_used', 0)),
        memoryTotalBytes: Math.max(0, Wire.number(d, 'memory_total', 0)),
        memoryPercent: Math.max(0, Math.min(100, Wire.number(d, 'memory_percent', 0))),
        todayTokens: Math.max(0, Wire.number(d, 'today_tokens', 0)),
        platform: Wire.text(d, 'platform')
      });
    }
    return out;
  }

  // Use the same successful windows read for the summary and the visible account cards.
  async refreshQuotas(client: ClientModel): Promise<void> {
    if (!client.connected || client.demo || !client.isAppInForeground()) return;
    const revision = ++this.quotaRevision, scope = client.scope(), generation = client.connectionGeneration();
    const source = this.subscriptions;
    await source.refresh(client, true);
    if (revision !== this.quotaRevision || !client.owns(generation, scope)) return;
    const rows = source.accounts.map((account: SubscriptionAccount) => Wire.parse(account.snapshot));
    const accounts = parseResourcesQuotaAccounts(Wire.payload(['accounts'], [rows]));
    this.tightestQuota = selectTightestQuotaSummary(accounts, Date.now());
    this.quotaLoaded = true;
    this.quotaError = source.lastReadFailed && this.tightestQuota === null;
  }

  async refresh(client: ClientModel, force: boolean = false): Promise<void> {
    const scope = client.scope();
    const generation = client.connectionGeneration();
    if (this.loadedScope && this.loadedScope !== scope) {
      this.reset();
    }
    this.loadedScope = scope;

    if (client.demo) {
      const demo = createDemoResourcesSnapshot();
      this.todaySummary = demo.todaySummary;
      this.todayCurve = demo.todayCurve;
      this.fleetMachines = demo.fleetMachines;
      this.fleetSummary = demo.fleetSummary;
      this.tightestQuota = demo.tightestQuota;
      this.quotaLoaded = true;
      this.quotaError = false;
      this.loading = false;
      this.lastUpdatedMs = Date.now();
      return;
    }

    if (!client.connected) {
      const fallbackMachines = this.seedMachinesFromClient(client);
      if (fallbackMachines.length > 0) {
        this.fleetMachines = fallbackMachines;
        this.fleetSummary = computeResourcesFleetSummary(fallbackMachines);
        if (this.todaySummary.source !== 'pace' && this.todaySummary.source !== 'hours') {
          this.todaySummary = evaluateResourcesTodaySummary(null, this.fleetSummary.todayTokensTotal);
        }
      }
      this.loading = false;
      return;
    }

    if (!force && this.loading) return;
    const rev = ++this.loadRevision;
    this.loading = true;
    const stillCurrent = (): boolean => this.loadRevision === rev && client.owns(generation, scope);

    const owners = client.directoryOwners();
    const activeOwners = owners.length > 0 ? owners : [client];

    let hoursResp: UsageHoursResponse | null = null;
    let hoursOk = false;
    const collectedMachines: ResourcesFleetMachineInput[] = [];
    const seenMachineIds = new Set<string>();
    const hoursTask = (async (): Promise<void> => {
      try {
        const raw = await client.repo().call('/api/v1/usage/hours?days=1', 'GET');
        if (!stillCurrent()) return;
        hoursResp = parseUsageHoursResponse(raw);
        hoursOk = true;
      } catch (err) {
        if (err instanceof HttpFailure && (err.status === 404 || err.status === 405)) {
          hoursOk = true;
        }
      }
    })();

    const metricsTask = Promise.allSettled(activeOwners.map(async (owner: ClientModel): Promise<void> => {
      if (!owner.connected) return;
      const oGen = owner.connectionGeneration();
      const oScope = owner.scope();
      try {
        const raw = await owner.repo().call('/api/v1/metrics', 'GET');
        if (!owner.owns(oGen, oScope) || !stillCurrent()) return;
        const parsed = parseMetricsMachines(raw);
        for (const m of parsed) {
          const uniq = oScope + ':' + m.id;
          if (!seenMachineIds.has(uniq)) {
            seenMachineIds.add(uniq);
            collectedMachines.push(m);
          }
        }
      } catch (_) {
        // Fallback seeded below if empty.
      }
    }));

    const windowsTask = this.refreshQuotas(client);
    await Promise.allSettled([hoursTask, metricsTask, windowsTask]);
    if (!stillCurrent()) return;

    const finalMachines = collectedMachines.length > 0 ? collectedMachines : this.seedMachinesFromClient(client);
    this.fleetMachines = finalMachines;
    this.fleetSummary = computeResourcesFleetSummary(finalMachines);
    if (hoursOk) {
      this.todaySummary = evaluateResourcesTodaySummary(hoursResp, this.fleetSummary.todayTokensTotal);
      this.todayCurve = buildResourcesTodayCurve(hoursResp);
    } else if (this.lastUpdatedMs === 0 || (this.todaySummary.source !== 'pace' && this.todaySummary.source !== 'hours')) {
      this.todaySummary = evaluateResourcesTodaySummary(null, this.fleetSummary.todayTokensTotal);
    }
    this.loading = false;
    this.lastUpdatedMs = Date.now();
  }
}
