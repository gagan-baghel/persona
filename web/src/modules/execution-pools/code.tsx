// The execution-pools module's lazy code (module.ts `load`): Settings › Models › Pools, Computer groups under
// Settings › Models › Computers, and the execution pool choice in New Agent.
import type { ModuleCode, ModuleModelsPageProps } from "../../core/module-host";
import { NewAgentPoolChoice } from "./NewAgentPoolChoice";
import { PoolsStudioView } from "./PoolsStudioView";
import { TopologyZonesCard } from "./TopologyZonesCard";

function PoolsModelsPage({ onMissing, onPage }: ModuleModelsPageProps) {
  return (
    <section id="settings-execution-pools" className="scroll-mt-4">
      <PoolsStudioView onMissing={onMissing} onConnections={() => onPage("connections")} />
    </section>
  );
}

function ComputersZonesRow() {
  return (
    <section id="settings-execution-zones" className="scroll-mt-4">
      <TopologyZonesCard />
    </section>
  );
}

export const code: ModuleCode = {
  modelsPages: { pools: PoolsModelsPage },
  settingsRows: { "models.computers": ComputersZonesRow },
  newAgent: { "advanced.options": NewAgentPoolChoice },
};
