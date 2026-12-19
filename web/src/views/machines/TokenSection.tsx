// Token usage on the Resources page (#21789): what the token calendar's line used to open in a dialog
// (assistant/TokenUsagePage.tsx), laid out across the page (ResourcesSummary.css); a project picked under By project
// opens in a dialog over it (TokenProjects.tsx ProjectDialog), the page staying where it was. Its own chunk, loaded
// with the page's sections.
import { useState } from "react";
import type { UsageProject } from "../../lib/usage-projects";
import TokenUsage from "../assistant/TokenUsagePage";

export default function TokenSection() {
  const [project, setProject] = useState<UsageProject | null>(null);
  return (
    <div className="rs-tokens" data-resources-tokens>
      <TokenUsage project={project} onProject={setProject} />
    </div>
  );
}
