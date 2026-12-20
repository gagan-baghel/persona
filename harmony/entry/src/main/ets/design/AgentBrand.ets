import { Colors } from './Colors';
import {
  DRIVER_FAMILY_AGY,
  DRIVER_FAMILY_CLAUDE,
  DRIVER_FAMILY_CODEX,
  DRIVER_FAMILY_TRAEX,
  driverLetterMark,
  resolveDriver
} from '../core/DriverDescriptor';
import type { DriverDescriptorWire, DriverResolveInput } from '../core/DriverDescriptor';

export interface AgentBrandBadgeData {
  readonly icon: Resource | undefined;
  readonly glyph: string;
  readonly color: ResourceColor;
  readonly brandKey: string;
  readonly displayName: string;
}

function brandInput(agent: string | DriverResolveInput, descriptor?: DriverDescriptorWire): DriverResolveInput {
  if (typeof agent === 'string') {
    return descriptor ? { agent, driver: descriptor } : { agent };
  }
  return descriptor && !agent.driver ? {
    agent: agent.agent,
    agentType: agent.agentType,
    launcher: agent.launcher,
    agentLabel: agent.agentLabel,
    sourceKind: agent.sourceKind,
    displayName: agent.displayName,
    driver: descriptor
  } : agent;
}

export function agentBrand(agent: string | DriverResolveInput, descriptor?: DriverDescriptorWire): Resource | undefined {
  const resolved = resolveDriver(brandInput(agent, descriptor));
  switch (resolved.iconKey) {
    case DRIVER_FAMILY_CLAUDE: return $r('app.media.agent_brand_claude');
    case DRIVER_FAMILY_CODEX: return $r('app.media.agent_brand_codex');
    case DRIVER_FAMILY_AGY: return $r('app.media.agent_brand_agy');
    case DRIVER_FAMILY_TRAEX: return $r('app.media.agent_brand_trae');
    case 'gemini': return $r('app.media.agent_brand_gemini');
    case 'opencode': return $r('app.media.agent_brand_opencode');
    default: return undefined;
  }
}

export function agentBrandColor(agent: string | DriverResolveInput, descriptor?: DriverDescriptorWire): ResourceColor {
  const resolved = resolveDriver(brandInput(agent, descriptor));
  switch (resolved.iconKey || resolved.family) {
    case DRIVER_FAMILY_CLAUDE: return $r('app.color.persona_brand_claude');
    case DRIVER_FAMILY_CODEX: return $r('app.color.persona_brand');
    case DRIVER_FAMILY_AGY: return Colors.chartBlue;
    case DRIVER_FAMILY_TRAEX: return Colors.positive;
    case 'opencode': return Colors.ai;
    default: return Colors.teal;
  }
}

export function agentBrandGlyph(agent: string | DriverResolveInput, descriptor?: DriverDescriptorWire): string {
  const resolved = resolveDriver(brandInput(agent, descriptor));
  return resolved.brandGlyph || driverLetterMark(resolved.displayName || resolved.id);
}

export function agentBrandBadge(agent: string | DriverResolveInput, descriptor?: DriverDescriptorWire): AgentBrandBadgeData {
  const input = brandInput(agent, descriptor);
  const resolved = resolveDriver(input);
  return {
    icon: agentBrand(input),
    glyph: resolved.brandGlyph || driverLetterMark(resolved.displayName || resolved.id),
    color: agentBrandColor(input),
    brandKey: resolved.iconKey,
    displayName: resolved.displayName || resolved.id
  };
}
