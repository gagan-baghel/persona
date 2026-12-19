import { describe, expect, it } from "vitest";
import fixture from "../../../spec/fixtures/hub-upgrade/events.json";
import { compatibleEnvelope } from "./compatibility";
import { hubNotice, type HubUpdateEvent } from "./hub-update";
import { DOCKER_COMMAND, dockerSteps, updateView, updateWorking } from "./hub-update-settings";

describe("the existing Hub update decoder", () => {
  for (const sample of fixture.cases) {
    it(`reads the Hub's ${sample.name} event`, () => {
      // This is the parsing path used by the WebSocket before it dispatches hub_update.
      const event = compatibleEnvelope<HubUpdateEvent>(JSON.parse(JSON.stringify(sample.event)));
      expect(event.type).toBe("hub_update");
      expect(event.redacted).toBe(true);
      expect(event.update.state).toBe(sample.state);
      expect(updateWorking(event.update)).toBe(sample.working);
      if (sample.name === "pinned Docker") {
        expect(event.update.can_update).toBe(false);
        expect(dockerSteps(event.update).steps.map(step => step.copy)).toEqual(["ghcr.io/nwverse/persona:2.0.0", DOCKER_COMMAND]);
        return;
      }
      expect(event.update.can_update).toBe(true);
      expect(event.update.latest?.held).toBeTruthy();
      const { upgrade, ...legacy } = event.update;
      expect(updateView(event.update)).toEqual(updateView(legacy));
      if (sample.name === "candidate checks" || sample.name === "recovery") {
        expect(hubNotice(event.update)).toEqual({
          kind: "upgrade_blocked",
          version: "v2.0.0",
          build: 200,
          candidateId: "22222222222222222222222222222222",
        });
      } else {
        expect(hubNotice(event.update)).toEqual(hubNotice(legacy));
      }
      if (sample.name === "legacy") {
        expect(upgrade).toBeUndefined();
      } else {
        expect(upgrade?.candidate_id).toBe("22222222222222222222222222222222");
        expect(upgrade?.checks?.map(c => c.severity)).toEqual(["blocking", "warning", "info"]);
      }
      if (sample.name === "backup") expect(upgrade?.attempt).toMatchObject({ phase: "backing_up", percent: 0 });
      if (sample.name === "recovery") expect(upgrade?.attempt?.next_step).toBe("inspect_local_recovery");
    });
  }
});
