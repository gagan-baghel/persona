import { useCallback, useEffect, useRef, useState } from "react";
import { t } from "../../../i18n";
import { errorText, onCredentialChange } from "../../../lib/api";
import {
  deletedLine, deleteIMessageData, imessageStatus, setIMessageAI,
  type ConnectorDeleted, type IMessageStatus,
} from "../../../lib/connectors";
import type { ScopedAssistantClient } from "../../../lib/scoped-assistant-api";

type BusyKind = "" | "ai" | "delete";
type PendingIMessageWrite =
  | { kind: "ai"; promise: Promise<IMessageStatus> }
  | { kind: "delete"; promise: Promise<ConnectorDeleted> };

const pendingWrites = new Map<string, PendingIMessageWrite>();
onCredentialChange(() => pendingWrites.clear());

function isAbortError(error: unknown): boolean {
  return typeof error === "object" && error !== null && (error as { name?: unknown }).name === "AbortError";
}

/** Shared by the Messages detail and extensions with a Messages connector. */
export function useIMessageSettings(client: ScopedAssistantClient, enabled: boolean, onChanged: () => void) {
  const [stateClient, setStateClient] = useState(client);
  const [st, setSt] = useState<IMessageStatus | null>(null);
  const [busy, setBusy] = useState<BusyKind>("");
  const [confirm, setConfirm] = useState(false);
  const [deleted, setDeleted] = useState("");
  const [error, setError] = useState("");

  const onChangedRef = useRef(onChanged);
  onChangedRef.current = onChanged;

  const life = useRef({
    live: false,
    scopeSeq: 0,
    reqSeq: 0,
    busy: "" as BusyKind,
    client,
    enabled,
  });

  const runRead = useCallback((
    target: ScopedAssistantClient,
    scopeSeq: number,
    reqSeq: number,
    fresh: boolean,
    abortRetries = 2,
  ) => {
    const currentRead = () => {
      const l = life.current;
      return l.live && l.scopeSeq === scopeSeq && l.reqSeq === reqSeq;
    };
    if (!currentRead()) return;
    const onError = (e: unknown) => {
      if (!currentRead()) return;
      if (isAbortError(e) && abortRetries > 0) {
        runRead(target, scopeSeq, reqSeq, true, abortRetries - 1);
        return;
      }
      setSt(null);
    };
    let req: Promise<IMessageStatus>;
    try {
      req = imessageStatus(target, fresh);
    } catch (e) {
      onError(e);
      return;
    }
    void req.then(
      (next) => {
        if (currentRead()) setSt(next);
      },
      onError,
    );
  }, []);

  const load = useCallback((fresh = false) => {
    const l = life.current;
    if (!l.live || !enabled || l.client !== client || l.busy || pendingWrites.has(client.key)) return;
    const scopeSeq = l.scopeSeq;
    const reqSeq = ++l.reqSeq;
    runRead(client, scopeSeq, reqSeq, fresh);
  }, [client, enabled, runRead]);

  useEffect(() => {
    const l = life.current;
    l.live = true;
    const scopeChanged = l.client !== client || l.enabled !== enabled;
    if (scopeChanged || !enabled) {
      l.client = client;
      l.enabled = enabled;
      l.scopeSeq += 1;
      l.reqSeq += 1;
      l.busy = "";
      setStateClient(client);
      setSt(null);
      setBusy("");
      setConfirm(false);
      setDeleted("");
      setError("");
    }
    if (!enabled) {
      return () => {
        l.live = false;
        l.reqSeq += 1;
        l.busy = "";
      };
    }

    const scopeSeq = l.scopeSeq;
    const reqSeq = ++l.reqSeq;
    const currentRead = () => l.live && l.scopeSeq === scopeSeq && l.reqSeq === reqSeq;

    const pending = pendingWrites.get(client.key);
    if (pending) {
      l.busy = pending.kind;
      setBusy(pending.kind);
      if (pending.kind === "ai") {
        void pending.promise.then(
          (next) => {
            if (pendingWrites.get(client.key) === pending) pendingWrites.delete(client.key);
            if (!currentRead()) return;
            l.busy = "";
            setBusy("");
            setSt(next);
            setDeleted("");
            setError("");
            onChangedRef.current();
          },
          (e) => {
            if (pendingWrites.get(client.key) === pending) pendingWrites.delete(client.key);
            if (!currentRead()) return;
            l.busy = "";
            setBusy("");
            setError(t("settings-hubconnector.imessage_ai_failed", { error: errorText(e) }));
            runRead(client, scopeSeq, reqSeq, true);
          },
        );
      } else {
        void pending.promise.then(
          (res) => {
            if (pendingWrites.get(client.key) === pending) pendingWrites.delete(client.key);
            if (!currentRead()) return;
            l.busy = "";
            setBusy("");
            setDeleted(deletedLine(res));
            setError("");
            setConfirm(false);
            onChangedRef.current();
            runRead(client, scopeSeq, reqSeq, true);
          },
          (e) => {
            if (pendingWrites.get(client.key) === pending) pendingWrites.delete(client.key);
            if (!currentRead()) return;
            l.busy = "";
            setBusy("");
            setError(t("settings-hubconnector.imessage_delete_failed", { error: errorText(e) }));
            setConfirm(false);
            runRead(client, scopeSeq, reqSeq, true);
          },
        );
      }
    } else {
      l.busy = "";
      setBusy("");
      runRead(client, scopeSeq, reqSeq, false);
    }

    return () => {
      l.live = false;
      l.reqSeq += 1;
      l.busy = "";
    };
  }, [client, enabled, runRead]);

  const active = enabled && stateClient === client;
  const ai = active ? st?.ai : undefined;
  const shownBusy: BusyKind = active ? busy : "";
  const shownConfirm = active && confirm;
  const shownDeleted = active ? deleted : "";
  const shownError = active ? error : "";
  const canDelete = ai === false && !shownBusy;

  const setAI = async (on: boolean) => {
    const l = life.current;
    if (!l.live || !enabled || l.client !== client || ai === undefined || l.busy || pendingWrites.has(client.key)) return;
    const scopeSeq = l.scopeSeq;
    const reqSeq = ++l.reqSeq;
    const clientKey = client.key;
    const stillHere = () => l.live && l.scopeSeq === scopeSeq && l.reqSeq === reqSeq;
    l.busy = "ai";
    setBusy("ai");
    let entry: PendingIMessageWrite | undefined;
    let next: IMessageStatus;
    try {
      const promise = setIMessageAI(on, client);
      entry = { kind: "ai", promise };
      pendingWrites.set(clientKey, entry);
      next = await promise;
    } catch (e) {
      if (entry && pendingWrites.get(clientKey) === entry) pendingWrites.delete(clientKey);
      if (stillHere()) {
        l.busy = "";
        setBusy("");
        setError(t("settings-hubconnector.imessage_ai_failed", { error: errorText(e) }));
      }
      return;
    }
    if (entry && pendingWrites.get(clientKey) === entry) pendingWrites.delete(clientKey);
    if (!stillHere()) return;
    l.busy = "";
    setBusy("");
    setSt(next);
    setDeleted("");
    setError("");
    onChangedRef.current();
  };

  const remove = async () => {
    const l = life.current;
    if (!l.live || !enabled || l.client !== client || ai !== false || l.busy || pendingWrites.has(client.key)) return;
    const scopeSeq = l.scopeSeq;
    const reqSeq = ++l.reqSeq;
    const clientKey = client.key;
    const stillHere = () => l.live && l.scopeSeq === scopeSeq && l.reqSeq === reqSeq;
    l.busy = "delete";
    setBusy("delete");
    let entry: PendingIMessageWrite | undefined;
    let res: ConnectorDeleted;
    try {
      const promise = deleteIMessageData(client);
      entry = { kind: "delete", promise };
      pendingWrites.set(clientKey, entry);
      res = await promise;
    } catch (e) {
      if (entry && pendingWrites.get(clientKey) === entry) pendingWrites.delete(clientKey);
      if (stillHere()) {
        l.busy = "";
        setBusy("");
        setError(t("settings-hubconnector.imessage_delete_failed", { error: errorText(e) }));
        setConfirm(false);
      }
      return;
    }
    if (entry && pendingWrites.get(clientKey) === entry) pendingWrites.delete(clientKey);
    if (!stillHere()) return;
    l.busy = "";
    setBusy("");
    setDeleted(deletedLine(res));
    setError("");
    setConfirm(false);
    onChangedRef.current();
  };

  return {
    ai,
    busy: shownBusy,
    deleted: shownDeleted,
    error: shownError,
    confirm: shownConfirm,
    canDelete,
    load,
    onAI: (on: boolean) => void setAI(on),
    onDelete: () => {
      const l = life.current;
      if (canDelete && l.live && enabled && l.client === client && !l.busy && !pendingWrites.has(client.key)) {
        setConfirm(true);
      }
    },
    onCancel: () => { if (shownBusy !== "delete" && life.current.busy !== "delete") setConfirm(false); },
    onConfirm: () => void remove(),
  };
}
