import { wire } from './host.mjs';

/**
 * Bridges a `host_replay` child-process `HostCore` into `CoreContinuityDriver`'s synchronous
 * `ContinuityCoreClient` contract so `TranscriptModel` executes against the real Rust continuity
 * runtime and bincode `Wire` codec on the host, while tracking every open/closed handle.
 */
export function createHostReplayTracker() {
  const queues = new Set();
  return {
    openedCount: 0,
    closedCount: 0,
    activeCount: 0,
    liveHandles: new Set(),
    ipcChain: Promise.resolve(),
    track(promise) {
      const p = promise.finally(() => { queues.delete(p); });
      queues.add(p);
      return p;
    },
    async whenSettled() {
      while (queues.size > 0) {
        await Promise.all([...queues]);
      }
    }
  };
}

export function createHostReplayContinuityFactory(core, tracker = createHostReplayTracker()) {
  return () => {
    let host = null;
    let handle = null;
    let closed = false;
    const pendingPatches = [];

    const enqueue = (fn) => {
      const next = tracker.ipcChain.then(fn);
      tracker.ipcChain = next.catch(() => {});
      tracker.track(tracker.ipcChain);
      return next;
    };

    return {
      open(nextHost) {
        if (closed) throw new Error('core is closed');
        host = nextHost;
        tracker.openedCount++;
        tracker.activeCount++;
        enqueue(async () => {
          if (closed) return;
          const config = await core.coreConfig();
          const created = await core.coreCreate(config);
          if (closed) {
            await core.coreClose(created);
            return;
          }
          handle = created;
          tracker.liveHandles.add(created);
        });
      },

      dispatch(action) {
        if (closed || !host) return false;
        const encoded = wire.encodeAction(action);
        const chat = action.chat;
        enqueue(async () => {
          if (closed || handle === null) return;
          await core.coreDispatch(handle, encoded);
          await core.coreFlush(handle, 5000);
          if (closed || handle === null) return;
          const callbacks = core.takeCallbacks(handle);
          for (const cb of callbacks) {
            if (closed) break;
            if (cb.kind === 'effect') {
              const effect = wire.decodeEffect(cb.bytes);
              host.run(effect);
            } else if (cb.kind === 'changed') {
              const patchBytes = await core.coreDrain(handle, chat);
              if (closed) break;
              const patch = wire.decodeChatPatch(patchBytes);
              pendingPatches.push(patch);
              host.changed(cb.version);
            }
          }
        });
        return true;
      },

      drain(_chat) {
        return pendingPatches.shift() ?? null;
      },

      flush(_timeoutMillis) {
        return !closed;
      },

      close() {
        if (closed) return;
        closed = true;
        tracker.closedCount++;
        tracker.activeCount--;
        enqueue(async () => {
          if (handle !== null) {
            const closing = handle;
            handle = null;
            await core.coreClose(closing);
            tracker.liveHandles.delete(closing);
            core.takeCallbacks(closing);
          }
        });
      }
    };
  };
}
