// A feature module's Settings category (core/module-host.ts `settingsTabs`, docs/web/web.md "Modules"): Settings draws
// it for a category no core page has. Its module's strings and code load on its first render, including categories
// that keep the user's history when the module is off.
import { createElement, Suspense } from "react";
import { lazyPage, type LazyPageComponent } from "../lib/lazy-page";
import { Loading } from "../ui/atoms";
import { loadModule, useModuleStates, type ModuleSettingsProps } from "./module-host";
import { enabledSettingsTabs } from "./module-settings";

const pages = new Map<string, LazyPageComponent<ModuleSettingsProps>>();

function pageOf(module: string, tab: string, manager?: string): LazyPageComponent<ModuleSettingsProps> {
  const key = manager ? `${module}/${tab}/${manager}` : `${module}/${tab}`;
  let page = pages.get(key);
  if (!page) {
    page = lazyPage(() => loadModule(module, manager).then((code) => code.settings![tab]!), { listed: false });
    pages.set(key, page);
  }
  return page;
}

export function ModuleSettingsPage({ tab, manager }: { tab: string; manager?: string }) {
  useModuleStates();
  const at = enabledSettingsTabs(undefined, manager).find((m) => m.key === tab);
  if (!at) return null;
  return <Suspense fallback={<Loading />}>{createElement(pageOf(at.module, tab, manager), { tab, manager })}</Suspense>;
}

/** Tests only. */
export function forgetModuleSettingsPages(): void {
  pages.clear();
}
