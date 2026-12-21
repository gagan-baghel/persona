import { expect, test } from "bun:test";
import { Hub, Secrets } from "./index.ts";

test("managed secrets send only the declared operation and preserve the winning key", async () => {
  const frames: { id: string; method: string; params: unknown }[] = [];
  const hub = new Hub(line => frames.push(JSON.parse(line)));
  const secrets = new Secrets(hub);
  const key = "vault_key", updated_at = "2026-01-01T00:00:00Z";
  const answer = <Result>(pending: Promise<Result>, method: string, params: unknown, result: Result) => {
    const frame = frames.shift()!;
    expect(frame.method).toBe(method);
    expect(frame.params).toEqual(params);
    hub.answer({ id: frame.id, result });
    return pending;
  };
  try {
    const init = await answer(secrets.putIfAbsent(key, "candidate"), "secrets.put",
      { key, value: "candidate", if_absent: true }, { created: false, updated_at });
    expect(init.created).toBe(false);
    const entry = await answer(secrets.get(key), "secrets.get", { key }, { exists: true, value: "winner", updated_at });
    expect(entry.value).toBe("winner");
    await answer(secrets.put(key, "replacement"), "secrets.put", { key, value: "replacement" }, { created: false, updated_at });
    const list = await answer(secrets.list(), "secrets.list", {}, { keys: [{ key, updated_at }] });
    expect(list.keys).toEqual([{ key, updated_at }]);
    await answer(secrets.delete(key), "secrets.delete", { key }, { deleted: true });
    const failed = secrets.get(key);
    hub.answer({ id: frames.shift()!.id, error: { code: "secrets_unavailable", message: "Unavailable" } });
    await expect(failed).rejects.toMatchObject({ code: "secrets_unavailable" });
    expect(frames).toHaveLength(0);
  } finally {
    hub.close();
  }
});
