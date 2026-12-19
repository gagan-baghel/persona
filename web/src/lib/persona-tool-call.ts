import { PERSONA_SERVERS } from "./compatibility";
import type { Item } from "./types";

const AGY_PERSONA_MCP_RE = new RegExp(`^mcp_(?:${[...PERSONA_SERVERS].join("|")})(?:_[0-9a-fA-F]{8,16})?_([a-z][a-z0-9_]*)$`);

/** Normalize Antigravity's single-underscore names, with or without its registration hash. */
export function canonicalMcpToolName(name?: string): string | undefined {
  if (typeof name !== "string") return undefined;
  const match = name.startsWith("mcp_") && AGY_PERSONA_MCP_RE.exec(name);
  return match ? `mcp__persona__${match[1]}` : name;
}

export function isPersonaMcpServer(server: string): boolean {
  return PERSONA_SERVERS.has(server.replace(/^plugin_/, ""));
}

function barePersonaName(name?: string): string | undefined {
  if (name?.startsWith("mcp__")) {
    const split = name.lastIndexOf("__");
    return split > 5 && isPersonaMcpServer(name.slice(5, split)) ? name.slice(split + 2) || undefined : undefined;
  }
  if (name?.startsWith("mcp_")) return undefined;
  const dot = name?.indexOf(".") ?? -1;
  if (name && dot > 0) return isPersonaMcpServer(name.slice(0, dot)) ? name.slice(dot + 1) || undefined : undefined;
  return name;
}

/** Read the effective display call from a recorded transcript item. */
export function readPersonaToolCall(use: Pick<Item, "tool_name" | "tool_input">) {
  const name = canonicalMcpToolName(use.tool_name);
  const bareName = barePersonaName(name);
  const input = use.tool_input;
  const original = { name, bareName, input };
  if (bareName !== "persona_tool_call" && bareName !== "persona_call") return original;
  if (!input || typeof input !== "object" || Array.isArray(input)) return original;
  const { name: inner, arguments: args, query } = input;
  if (typeof inner !== "string" || !Object.keys(input).every((key) =>
    key === "name" || key === "arguments" || key === "query" && bareName === "persona_call")) return original;
  if (query != null && typeof query !== "string") return original;
  if (args != null && (typeof args !== "object" || Array.isArray(args))) return original;
  const tool = barePersonaName(canonicalMcpToolName(inner.trim()));
  if (!tool || !/^[a-z][a-z\d_-]*$/i.test(tool) || tool === "persona_tool_call" || tool === "persona_call"
    || tool === "persona_tools_search" || tool === "work_tools_search") return original;
  return { name: `mcp__persona__${tool}`, bareName: tool, input: args as Item["tool_input"] ?? {} };
}
