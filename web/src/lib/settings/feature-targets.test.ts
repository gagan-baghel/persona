import { describe, expect, it } from "vitest";
import type { FeatureDecision } from "../types";
import {
  isFeatureSettledAtTarget,
  matchNamedFeatureTarget,
  resolveFeaturePlacement,
  resolveNamedSettingsLocation,
  showsFeatureInLabs,
} from "./feature-targets";

const decision = (
  id: string,
  overrides: Partial<FeatureDecision> = {},
): FeatureDecision => ({
  id,
  stage: "beta",
  effective: false,
  source: "channel",
  cost: "none",
  ...overrides,
});

describe("feature-targets unified display placement resolver", () => {
  it("keeps windowed features in Labs before expiry while associating their declared settings_target", () => {
    const features = [
      decision("sidebar_keep_place", { display_placement: "labs", settings_target: "appearance.sidebar-keep-place" }),
      decision("agents_highlights", { display_placement: "labs", settings_target: "agents.highlights" }),
    ];

    expect(resolveFeaturePlacement("sidebar_keep_place", features)).toMatchObject({
      placement: "labs",
      target: { target: "appearance.sidebar-keep-place", category: "appearance" },
    });
    expect(resolveFeaturePlacement("agents_highlights", features)).toMatchObject({
      placement: "labs",
      target: { target: "agents.highlights", category: "agents" },
    });
    expect(showsFeatureInLabs("sidebar_keep_place", features)).toBe(true);
    expect(showsFeatureInLabs("agents_highlights", features)).toBe(true);
    expect(isFeatureSettledAtTarget("appearance.sidebar-keep-place", features)).toBe(false);
    expect(isFeatureSettledAtTarget("agents.highlights", features)).toBe(false);

    expect(resolveNamedSettingsLocation("appearance.sidebar-keep-place", features)).toMatchObject({
      placement: "labs",
      category: "labs",
      anchor: "configuration-sidebar-keep-place-keep_place",
      path: "/settings/labs#configuration-sidebar-keep-place-keep_place",
    });
    expect(resolveNamedSettingsLocation("agents.highlights", features)).toMatchObject({
      placement: "labs",
      category: "labs",
      anchor: "configuration-assistant-agents-highlights-agents_highlights",
      path: "/settings/labs#configuration-assistant-agents-highlights-agents_highlights",
    });
  });

  it("settles windowed features into their declared advanced destinations on and after expiry", () => {
    const features = [
      decision("sidebar_keep_place", { display_placement: "advanced", settings_target: "appearance.sidebar-keep-place" }),
      decision("agents_highlights", { display_placement: "advanced", settings_target: "agents.highlights" }),
    ];

    expect(showsFeatureInLabs("sidebar_keep_place", features)).toBe(false);
    expect(showsFeatureInLabs("agents_highlights", features)).toBe(false);
    expect(isFeatureSettledAtTarget("appearance.sidebar-keep-place", features)).toBe(true);
    expect(isFeatureSettledAtTarget("agents.highlights", features)).toBe(true);

    expect(resolveNamedSettingsLocation("appearance.sidebar-keep-place", features)).toMatchObject({
      placement: "advanced",
      category: "appearance",
      anchor: "sidebar-keep-place",
      path: "/settings/appearance#sidebar-keep-place",
    });
    expect(resolveNamedSettingsLocation("agents.highlights", features)).toMatchObject({
      placement: "advanced",
      category: "agents",
      anchor: "highlights",
      path: "/settings/agents#highlights",
    });
  });

  it("falls back to Labs on older hubs, unknown placements, or unregistered/mismatched targets", () => {
    // Older hub: no features array at all.
    expect(showsFeatureInLabs("sidebar_keep_place", undefined)).toBe(true);
    expect(showsFeatureInLabs("agents_highlights", null)).toBe(true);
    expect(isFeatureSettledAtTarget("appearance.sidebar-keep-place", undefined)).toBe(false);
    expect(isFeatureSettledAtTarget("agents.highlights", undefined)).toBe(false);

    // Older hub or unwindowed feature: omits display_placement and settings_target.
    const omitted = [decision("sidebar_keep_place"), decision("agents_highlights")];
    expect(showsFeatureInLabs("sidebar_keep_place", omitted)).toBe(true);
    expect(showsFeatureInLabs("agents_highlights", omitted)).toBe(true);

    // Unknown placement string from a newer server.
    const unknownPlacement = [
      decision("sidebar_keep_place", {
        display_placement: "sidebar" as unknown as FeatureDecision["display_placement"],
        settings_target: "appearance.sidebar-keep-place",
      }),
    ];
    expect(showsFeatureInLabs("sidebar_keep_place", unknownPlacement)).toBe(true);
    expect(isFeatureSettledAtTarget("appearance.sidebar-keep-place", unknownPlacement)).toBe(false);

    // Unregistered settings_target.
    const unregisteredTarget = [
      decision("agents_highlights", { display_placement: "advanced", settings_target: "agents.unknown_slot" }),
    ];
    expect(showsFeatureInLabs("agents_highlights", unregisteredTarget)).toBe(true);
    expect(isFeatureSettledAtTarget("agents.highlights", unregisteredTarget)).toBe(false);

    // Mismatched settings_target belonging to another feature.
    const mismatchedTarget = [
      decision("agents_highlights", { display_placement: "advanced", settings_target: "appearance.sidebar-keep-place" }),
    ];
    expect(showsFeatureInLabs("agents_highlights", mismatchedTarget)).toBe(true);
    expect(isFeatureSettledAtTarget("appearance.sidebar-keep-place", mismatchedTarget)).toBe(false);
    expect(isFeatureSettledAtTarget("agents.highlights", mismatchedTarget)).toBe(false);
  });

  it("matches named targets across dotted IDs, legacy labs aliases, and both Settings paths", () => {
    expect(matchNamedFeatureTarget("appearance.sidebar-keep-place")?.featureId).toBe("sidebar_keep_place");
    expect(matchNamedFeatureTarget("labs.sidebar_keep_place")?.featureId).toBe("sidebar_keep_place");
    expect(matchNamedFeatureTarget(undefined, "/settings/appearance#sidebar-keep-place")?.featureId).toBe("sidebar_keep_place");
    expect(matchNamedFeatureTarget(undefined, "/settings/labs#configuration-sidebar-keep-place-keep_place")?.featureId).toBe("sidebar_keep_place");

    expect(matchNamedFeatureTarget("agents.highlights")?.featureId).toBe("agents_highlights");
    expect(matchNamedFeatureTarget("labs.agents_highlights")?.featureId).toBe("agents_highlights");
    expect(matchNamedFeatureTarget(undefined, "/settings/agents#highlights")?.featureId).toBe("agents_highlights");
    expect(matchNamedFeatureTarget(undefined, "/settings/labs#configuration-assistant-agents-highlights-agents_highlights")?.featureId).toBe("agents_highlights");
    expect(matchNamedFeatureTarget("assistant.orchestration_policy", "/settings/automation#orchestration-policy")).toBeUndefined();
  });
});
