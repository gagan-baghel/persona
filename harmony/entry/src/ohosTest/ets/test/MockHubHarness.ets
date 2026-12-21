import type { BusinessError } from '@kit.BasicServicesKit';
import { http } from '@kit.NetworkKit';
import { describe, expect, it } from '@ohos/hypium';
import { fixtureArgument } from './NativeTransport.test';

export function mockHubBaseUrl(): string {
  return fixtureArgument('mockHubUrl').trim().replace(/\/+$/, '');
}

export function mockHubToken(): string {
  return fixtureArgument('mockHubToken') || 'mock';
}

async function mockHubRequest(path: string, method: http.RequestMethod,
  body?: Record<string, Object>): Promise<Record<string, Object>> {
  const baseUrl: string = mockHubBaseUrl();
  if (!/^http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/.test(baseUrl) || !path.startsWith('/') || path.startsWith('//')) {
    throw new Error('Expected a loopback mock Hub and an absolute path');
  }
  const headers: Record<string, string> = {
    'Authorization': 'Bearer ' + mockHubToken(),
    'Content-Type': 'application/json'
  };
  const options: http.HttpRequestOptions = {
    method: method,
    header: headers,
    expectDataType: http.HttpDataType.STRING,
    connectTimeout: 10000,
    readTimeout: 10000,
    usingCache: false,
    usingProxy: false,
    maxRedirects: 0
  };
  if (body !== undefined) options.extraData = JSON.stringify(body);
  const client: http.HttpRequest = http.createHttp();
  let response: http.HttpResponse;
  try {
    response = await client.request(baseUrl + path, options);
  } catch (error) {
    throw new Error('Mock Hub network error ' + String((error as BusinessError).code));
  } finally {
    client.destroy();
  }
  if (response.responseCode < 200 || response.responseCode >= 300) {
    throw new Error('Mock Hub HTTP ' + String(response.responseCode));
  }
  if (typeof response.result !== 'string') throw new Error('Expected mock Hub JSON text');
  const value: Object = JSON.parse(response.result) as Object;
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    throw new Error('Expected a mock Hub JSON object');
  }
  return value as Record<string, Object>;
}

export function mockHubGetJson(path: string): Promise<Record<string, Object>> {
  return mockHubRequest(path, http.RequestMethod.GET);
}

export function mockHubPostJson(path: string, body: Record<string, Object>): Promise<Record<string, Object>> {
  return mockHubRequest(path, http.RequestMethod.POST, body);
}

export function mockHubSmokeTests(): void {
  describe('MockHubHarnessSmoke', (): void => {
    it('reads_authenticated_machines_and_the_task_start_log_over_rport', 0, async (): Promise<void> => {
      expect(mockHubBaseUrl().length > 0).assertTrue();
      const machines: Record<string, Object> = await mockHubGetJson('/api/v1/machines');
      expect(Array.isArray(machines['machines'])).assertTrue();
      const starts: Record<string, Object> = await mockHubGetJson('/mock/plan-starts');
      expect(Array.isArray(starts['requests'])).assertTrue();
    });
  });
}
