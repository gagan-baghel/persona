import type { Hub } from "./index.ts";
import type * as wire from "./wire.ts";

export class Secrets {
  constructor(private readonly hub: Pick<Hub, "call">) {}

  get(key: string): Promise<wire.SecretsGetResult> {
    return this.hub.call("secrets.get", { key });
  }

  put(key: string, value: string): Promise<wire.SecretsPutResult> {
    return this.hub.call("secrets.put", { key, value });
  }

  putIfAbsent(key: string, value: string): Promise<wire.SecretsPutResult> {
    return this.hub.call("secrets.put", { key, value, if_absent: true });
  }

  delete(key: string): Promise<wire.SecretsDeleteResult> {
    return this.hub.call("secrets.delete", { key });
  }

  list(): Promise<wire.SecretsListResult> {
    return this.hub.call("secrets.list", {});
  }
}
