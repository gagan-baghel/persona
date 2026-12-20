// Lightweight runtime launcher for CloseAgentDialog (#7125): keeps CloseAgentHost's controlled-DI harness off the
// first screen while listening to onOpenCloseAgent and loading CloseAgentDialog only when an action opens it.
import { useEffect, useState } from "react";
import { onOpenCloseAgent } from "../../../lib/close-agent";
import { machineWithHub } from "../../../lib/mesh";
import { useStore } from "../../../lib/store";
import type { Session } from "../../../lib/types";
import { lazyDialog } from "../../LazyOverlay";

const CloseAgentDialog = lazyDialog(() => import("../../chat/CloseAgentDialog").then((m) => m.CloseAgentDialog));

function CloseAgentOpen({ session, onClose }: { session: Session; onClose: () => void }) {
  const machines = useStore((st) => st.machines);
  const machineName = machineWithHub(session.machine_id, machines);
  return (
    <CloseAgentDialog
      key={`${session.machine_id}/${session.session_id}`}
      open
      session={session}
      machineName={machineName}
      onClose={onClose}
    />
  );
}

/** Subscribes to close-agent requests and mounts CloseAgentDialog only while a session is open. */
export function CloseAgentLauncher() {
  const [session, setSession] = useState<Session | null>(null);
  useEffect(() => onOpenCloseAgent(setSession), []);
  if (!session) return null;
  return <CloseAgentOpen session={session} onClose={() => setSession(null)} />;
}
