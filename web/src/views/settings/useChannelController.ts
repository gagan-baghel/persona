import { useLayoutEffect, useMemo, useState } from "react";
import { t } from "../../i18n";
import { errorText, isAbort } from "../../lib/api";
import {
  bindChannel, channelDetail, forgetChannels, testChannel, unbindChannel,
  type ChannelDetail, type ChannelUpdateBody,
} from "../../lib/channels";
import { ConfigurationController } from "../../lib/configuration/controller";
import { currentAssistant, ownedAssistant } from "../../lib/scoped-assistant-api";
import { toast } from "../../ui/atoms";
import { channelRoutingSource, isChannelSettingsMoved, saveChannelFields } from "./integrations/model";
import { abortedConfiguration, ResourceConfiguration, resourceConfigurations } from "./integrations/resourceConfiguration";
import { useResourceConfiguration } from "./integrations/useResourceConfiguration";
import { useScopedAssistant } from "../../lib/useScopedAssistant";

type TestFeedback = { tone: "ok" | "error"; text: string };
type ChannelRouting = { form: ConfigurationController; start: () => () => void; reload: () => Promise<void> };

export interface ChannelController {
  resourceKey?: string;
  detail: ChannelDetail | null;
  error: string;
  /** Plain-language notice when a channel write was rejected with HTTP 409 settings_moved; cleared after refreshing. */
  conflict: string;
  loading: boolean;
  busy: string;
  routing?: ChannelRouting;
  testFeedback: TestFeedback | null;
  load: () => Promise<void>;
  bind: (step: string, values: Record<string, string>) => ReturnType<typeof bindChannel>;
  change: (what: string, body: ChannelUpdateBody) => Promise<void>;
  unbind: () => Promise<boolean>;
  runTest: () => Promise<void>;
}

const channels = resourceConfigurations((id, client) => {
  const resource = new ResourceConfiguration(id, client, { read: () => channelDetail(id, client) });
  const source = channelRoutingSource(resource);
  const form = new ConfigurationController(source);
  let started = false;
  let wasUnconfirmed = false;
  const stopRecovery = resource.subscribe(() => {
    const { unconfirmed, saveError } = resource.snapshot();
    if (wasUnconfirmed && !unconfirmed && !saveError && form.snapshot().blocked) form.reload();
    wasUnconfirmed = unconfirmed;
  });
  const routing: ChannelRouting = {
    form,
    start() {
      if (!started) {
        started = true;
        form.start();
      }
      const request = new AbortController();
      void source.confirm(request.signal);
      return () => request.abort();
    },
    async reload() {
      await resource.refresh();
      await source.confirm();
      if (!resource.snapshot().readError) form.reload();
    },
  };
  return { resource, routing, retire: () => { stopRecovery(); form.dispose(); resource.retire(); } };
});

const noChannel = async () => {};

/** The channel detail and routing form share the resource even when their hosts remount. */
export function useChannelController(channelId: string | null, manager?: string): ChannelController {
  const { client, routing } = useScopedAssistant(manager === undefined ? currentAssistant : ownedAssistant(manager), "channel", channelId ?? "");
  const entry = channelId ? channels.get(channelId, client) : undefined;
  const resource = entry?.resource;
  const state = useResourceConfiguration(resource, routing);
  const view = useMemo(() => ({ active: false }), [entry]);
  useLayoutEffect(() => {
    view.active = true;
    return () => { view.active = false; };
  }, [view]);
  const [testFeedback, setTestFeedback] = useState<{ view: typeof view; feedback: TestFeedback } | null>(null);
  const [conflictState, setConflictState] = useState<{ view: typeof view; remote: ChannelDetail | null; text: string } | null>(null);
  const notifyError = (error: unknown) => {
    if (view.active && !isAbort(error)) toast(errorText(error), "error");
  };

  const load = async () => {
    if (!resource) return;
    await resource.refresh();
    if (!resource.snapshot().readError) {
      if (view.active) setConflictState(null);
      if (entry?.routing.form.snapshot().blocked) entry.routing.form.reload();
    }
  };

  const change: ChannelController["change"] = async (label, body) => {
    if (!resource || !view.active) return;
    try {
      if (await saveChannelFields(resource, label, body)) {
        if (view.active) setConflictState(null);
        forgetChannels();
      }
    } catch (error) {
      if (isChannelSettingsMoved(error)) {
        if (view.active) {
          setConflictState({
            view,
            remote: resource.snapshot().remote,
            text: t("settings-channels.settings_moved"),
          });
        }
        return;
      }
      notifyError(error);
    }
  };
  const unbind = async () => {
    if (!resource || !view.active || resource.snapshot().saving) return false;
    try {
      const next = await resource.save({
        label: "unbind",
        prepare: () => ({ send: () => unbindChannel(resource.id, resource.client) }),
      });
      if (next) forgetChannels();
      return !!next && view.active;
    } catch (error) {
      notifyError(error);
      return false;
    }
  };
  const bind: ChannelController["bind"] = async (step, values) => {
    if (!resource || !view.active) throw abortedConfiguration();
    const prompt = await bindChannel(resource.id, step, values, resource.client);
    if (!view.active) throw abortedConfiguration();
    return prompt;
  };
  const runTest = async () => {
    const initial = resource?.snapshot().remote;
    if (!resource || !view.active || resource.snapshot().saving || !initial) return;
    setTestFeedback(null);
    try {
      let result: Awaited<ReturnType<typeof testChannel>> | undefined;
      await resource.save({
        label: "test",
        prepare: () => ({
          send: async () => {
            result = await testChannel(resource.id, resource.client);
          },
        }),
      });
      if (!view.active) return;
      const text = result?.note || t(initial.capabilities.reply_only || result?.reply_only
        ? "settings-channels.connection_ok" : "settings-channels.test_sent", { name: initial.name });
      setTestFeedback({ view, feedback: { tone: "ok", text } });
      toast(text, "ok");
    } catch (error) {
      if (view.active && !isAbort(error)) {
        setTestFeedback({ view, feedback: { tone: "error", text: errorText(error) } });
        notifyError(error);
      }
    }
  };

  return {
    resourceKey: resource?.client.key,
    detail: state.remote,
    error: state.readError ? errorText(state.readError) : "",
    conflict: conflictState && conflictState.view === view && conflictState.remote === state.remote ? conflictState.text : "",
    loading: state.loading,
    busy: state.saving ?? "",
    routing: entry?.routing,
    load: resource ? load : noChannel,
    bind,
    change,
    unbind,
    runTest,
    testFeedback: testFeedback?.view === view ? testFeedback.feedback : null,
  };
}
