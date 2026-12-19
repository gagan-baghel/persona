import { subscribeTerminalLocalOutput, terminalLocalOutputEnabled } from "../../../lib/labs";
import { onHubEvent } from "../../../lib/store";
import type { TerminalFrame } from "../../../lib/terminal";
import { desktopTerminalLocal, isTerminalOutputSecret, type TerminalLocalBridge } from "./local-bridge";

const PROBE_TIMEOUT_MS = 1_000;
const FIRST_RETRY_MS = 1_000;
const MAX_RETRY_MS = 30_000;

export interface TerminalOutputAuthRequest {
  type: "terminal_output_auth";
  machine_id: string;
  session_id: string;
  local_machine_id: string;
  nonce: string;
}

interface Options {
  machineId: string;
  sessionId: string;
  paneAddress?: string;
  probes: TerminalLocalProbes;
  eligible: () => boolean;
  sendAuth: (request: TerminalOutputAuthRequest) => void;
  offer: (frame: TerminalFrame, generation: number) => boolean;
  onDrop: () => void;
}

interface Subscription {
  generation: number;
  epoch: string;
}

interface Attempt {
  subscription: Subscription;
  bridge: TerminalLocalBridge;
  deadline: ReturnType<typeof setTimeout>;
  finishPrepare: ((notLocal: boolean) => void) | null;
  prepared?: { handle: string; machineId: string; nonce: string };
  confirming?: boolean;
}

/** Panes share remote identities, while each local pane gets its own reservation. */
export class TerminalLocalProbes {
  private remote = new Set<string>();
  private readonly checking = new Map<string, symbol>();

  begin(machineId: string): ((notLocal: boolean) => void) | null {
    if (this.remote.has(machineId) || this.checking.has(machineId)) return null;
    const token = Symbol();
    const remote = this.remote;
    this.checking.set(machineId, token);
    return (notLocal) => {
      if (this.checking.get(machineId) === token) this.checking.delete(machineId);
      // A slow definitive answer still applies in the same Hub and Labs epoch after the UI deadline.
      if (notLocal) remote.add(machineId);
    };
  }

  reset() {
    this.remote = new Set();
    this.checking.clear();
  }
}

let browserProbes: TerminalLocalProbes | undefined;

/** Keep observing the Hub and Labs even when no panes are open, so a new pane cannot inherit an old decision. */
export function terminalLocalProbes(): TerminalLocalProbes {
  if (browserProbes) return browserProbes;
  const probes = new TerminalLocalProbes();
  onHubEvent("hello", () => probes.reset());
  let enabled = terminalLocalOutputEnabled();
  subscribeTerminalLocalOutput((next) => {
    if (next && !enabled) probes.reset();
    enabled = next;
  });
  browserProbes = probes;
  return probes;
}

/** The optional output-only shortcut for one live Hub subscription. */
export class LocalTerminalOutput {
  private subscription: Subscription | null = null;
  private attempt: Attempt | null = null;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private retryDelay = FIRST_RETRY_MS;
  private unsupported = false;

  constructor(private readonly options: Options) {}

  refresh(generation: number, epoch: string | null): void {
    if (!epoch || !this.options.eligible()) {
      this.stop();
      return;
    }
    if (this.subscription?.generation !== generation || this.subscription.epoch !== epoch) {
      this.stop();
      this.subscription = { generation, epoch };
    }
    this.probe();
  }

  /** Invalidates pending reads immediately. A late prepare reply is closed by its own continuation. */
  stop(): void {
    this.subscription = null;
    if (this.retryTimer !== null) clearTimeout(this.retryTimer);
    this.retryTimer = null;
    this.retryDelay = FIRST_RETRY_MS;
    this.cancelAttempt();
  }

  /** Keep the Hub watch and the frames it already shares with the local path. */
  drop(): void {
    if (!this.attempt) return;
    this.cancelAttempt();
    if (this.subscription && this.options.eligible()) {
      this.retryTimer = setTimeout(() => {
        this.retryTimer = null;
        this.probe();
      }, this.retryDelay);
      this.retryDelay = Math.min(MAX_RETRY_MS, this.retryDelay * 2);
    }
    this.options.onDrop();
  }

  onAuth(msg: Record<string, unknown>): void {
    const attempt = this.attempt;
    if (!attempt?.prepared || attempt.confirming || msg.nonce !== attempt.prepared.nonce ||
        msg.machine_id !== this.options.machineId || msg.session_id !== this.options.sessionId) return;
    if (!this.options.eligible()) {
      this.stop();
      return;
    }
    const { canonical_machine_id: machineId, commitment } = msg;
    if (msg.status !== "admitted" || machineId !== attempt.prepared.machineId ||
        !isTerminalOutputSecret(commitment) || msg.lease_ms !== 15_000 || msg.renewal_ms !== 5_000) {
      this.drop();
      return;
    }
    attempt.confirming = true;
    void this.read(attempt, attempt.prepared.handle, commitment);
  }

  private probe(): void {
    if (!this.subscription || this.attempt || this.retryTimer !== null || this.unsupported || !this.options.eligible()) return;
    const finishPrepare = this.options.probes.begin(this.options.machineId);
    if (!finishPrepare) return;
    const bridge = desktopTerminalLocal();
    if (!bridge) {
      finishPrepare(false);
      this.unsupported = true; // the preload surface is fixed for this document
      return;
    }
    const attempt: Attempt = {
      subscription: this.subscription,
      bridge,
      finishPrepare,
      deadline: setTimeout(() => {
        attempt.finishPrepare?.(false);
        if (this.attempt === attempt) this.drop();
      }, PROBE_TIMEOUT_MS),
    };
    this.attempt = attempt;
    void this.prepare(attempt);
  }

  private async prepare(attempt: Attempt): Promise<void> {
    try {
      const { machineId, sessionId, paneAddress } = this.options;
      const prepared = await attempt.bridge.prepare({ machineId, sessionId, ...(paneAddress === undefined ? {} : { paneAddress }) });
      const reason = prepared?.ok === false ? prepared.reason : undefined;
      this.finishPrepare(attempt, reason === "not_local");
      if (this.attempt !== attempt) {
        clearTimeout(attempt.deadline);
        if (prepared?.ok) void attempt.bridge.close(prepared.handle);
        return;
      }
      if (!prepared?.ok) {
        if (reason === "not_local" || reason === "unsupported" || reason === "denied") {
          if (reason !== "not_local") this.unsupported = true;
          this.cancelAttempt();
        } else this.drop();
        return;
      }
      attempt.prepared = prepared;
      if (!this.options.eligible()) {
        this.stop();
        return;
      }
      this.options.sendAuth({
        type: "terminal_output_auth",
        machine_id: this.options.machineId,
        session_id: this.options.sessionId,
        local_machine_id: prepared.machineId,
        nonce: prepared.nonce,
      });
    } catch {
      this.finishPrepare(attempt);
      if (this.attempt === attempt) this.drop();
      else clearTimeout(attempt.deadline);
    }
  }

  private async read(attempt: Attempt, handle: string, commitment: string): Promise<void> {
    try {
      const confirmed = await attempt.bridge.confirm(handle, commitment);
      if (this.attempt !== attempt) return;
      if (!confirmed?.ok) {
        this.drop();
        return;
      }
      clearTimeout(attempt.deadline);
      while (this.attempt === attempt) {
        const batch = await attempt.bridge.read(handle);
        if (this.attempt !== attempt) return;
        if (!this.options.eligible()) {
          this.stop();
          return;
        }
        const { epoch, generation } = attempt.subscription;
        if (!batch || batch.closed || batch.reason !== undefined || !batch.frames.length ||
          !batch.frames.every((frame) => this.attempt === attempt && frame.epoch === epoch && this.options.offer(frame, generation))) {
          if (this.attempt !== attempt) return;
          this.drop();
          return;
        }
        this.retryDelay = FIRST_RETRY_MS;
      }
    } catch {
      if (this.attempt === attempt) this.drop();
    }
  }

  private finishPrepare(attempt: Attempt, notLocal = false) {
    attempt.finishPrepare?.(notLocal);
    attempt.finishPrepare = null;
  }

  private cancelAttempt(): void {
    const attempt = this.attempt;
    this.attempt = null;
    if (!attempt) return;
    // A pane that closes mid-probe still holds the machine check until its reply or the one-second deadline.
    if (!attempt.finishPrepare) clearTimeout(attempt.deadline);
    if (attempt.prepared) void attempt.bridge.close(attempt.prepared.handle);
  }
}
