// Settings v2 Repositories page (#24153):
// Single source of truth for bound repository URLs and aliases consumed by chat @repository,
// Agents, and task workspaces — preserving the lazyPage + PageBoundary boundary.
import { Suspense, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, subscribeCredentialOwner } from "../../lib/api";
import { lazyPage } from "../../lib/lazy-page";
import { Loading } from "../../ui/atoms";
import { PageBoundary } from "../PageBoundary";
import { ConfigurationManager } from "../settings/ConfigurationManager";
import { Group, SettingsHint } from "../settings/SettingsParts";

const Repositories = lazyPage(() => import("../settings/Repositories").then((m) => m.Repositories));

export interface RepositoriesPageProps {
  manager?: string;
}

export function RepositoriesPage({ manager }: RepositoriesPageProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner);

  return (
    <div className="sv2-repositories-page" data-sv2-repositories-page="">
      <Group anchor="repositories-intro">
        <SettingsHint>{t("settings-v2.repositories_intro")}</SettingsHint>
      </Group>

      <ConfigurationManager manager={manager}>
        {(target) => (
          <PageBoundary page="repositories">
            <Suspense
              fallback={
                <Group title={t("settings-repositories.title")} anchor="repositories">
                  <div className="px-4 py-4">
                    <Loading />
                  </div>
                </Group>
              }
            >
              <Repositories key={`${target}:${owner}`} manager={target} owner={owner} defaultExpanded />
            </Suspense>
          </PageBoundary>
        )}
      </ConfigurationManager>
    </div>
  );
}
