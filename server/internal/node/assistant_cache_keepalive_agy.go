package node

import (
	"context"
	"maps"
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
)

type runtimeCacheExecutionKey struct{}

func (n *Node) agyCacheWarmResources(h *runtimeConn, launcher string, c assistantCompaction, e modelExecution, excluded bool) (runnerproto.Resources, cacheWarmRoute, string, bool) {
	if !localAgyCompactionRuntime(h) || !h.assistantEnvironment() || excluded || e.Strict || e.CacheKeepalive == nil || !e.CacheKeepalive.Enabled || !e.CacheKeepalive.Valid() || !e.CacheKeepalive.CloudCode.Enabled || !c.endpointKnown {
		return runnerproto.Resources{}, cacheWarmRoute{}, "", false
	}
	n.cacheWarmPool().setCacheWarmEnabled(true)
	ch, err := n.agyChannelForRuntime(context.Background(), h, launcher)
	if err != nil || ch != nil && ch.AuthMode != "oauth" {
		return runnerproto.Resources{}, cacheWarmRoute{}, "", false
	}
	env := envListToMap(os.Environ())
	if ch != nil {
		maps.Copy(env, ch.Env)
	}
	if strings.TrimSpace(env["GEMINI_API_KEY"]) != "" || strings.EqualFold(env["PERSONA_AGY_MODEL_PROVIDER"], "gemini") || strings.EqualFold(env["PERSONA_AGY_MODEL_PROVIDER"], "openai") {
		return runnerproto.Resources{}, cacheWarmRoute{}, "", false
	}
	upstream := strings.TrimSpace(env["CLOUD_CODE_URL"])
	if upstream == "" {
		upstream = "https://cloudcode-pa.googleapis.com"
	}
	route := cacheWarmRoute{launcher, upstream}
	stamp := n.cacheWarmLauncherStamp(launcher)
	if n.cacheWarmPool().cacheWarmBypassed(route, stamp) {
		return runnerproto.Resources{}, route, stamp, false
	}
	return runnerproto.Resources{CachePolicy: e.CacheKeepalive, CacheUpstream: upstream, ProxyEnv: resolveProxyEnvFromLayers(nil, env)}, route, stamp, true
}

// A lease starts before the runtime assigns its id and is bound only after a successful start.
func (n *Node) agyCacheWarmEnvironment(ctx context.Context, h *runtimeConn, id, launcher string, ch *agyChannelSpec, env map[string]string, excluded bool) (map[string]string, func(), func(string), bool) {
	noop := func() {}
	bindNoop := func(string) {}
	e, _ := ctx.Value(runtimeCacheExecutionKey{}).(modelExecution)
	c := assistantCompaction{endpointKnown: true}
	resources, _, _, ok := n.agyCacheWarmResources(h, launcher, c, e, excluded)
	if !ok {
		n.forgetCacheWarm(id)
		b := n.cacheWarmPool()
		b.mu.Lock()
		entry := b.entries[id]
		b.mu.Unlock()
		if entry != nil && entry.proxy.Tripped() {
			retire := func(string) {
				b.mu.Lock()
				if b.entries[id] == entry {
					delete(b.entries, id)
				}
				b.mu.Unlock()
				entry.proxy.Close()
			}
			return env, noop, retire, true
		}
		return env, noop, bindNoop, false
	}
	b := n.cacheWarmPool()
	b.mu.Lock()
	entry := b.entries[id]
	b.mu.Unlock()
	var p assistantCacheProxy
	fresh := false
	if entry != nil && !entry.proxy.Tripped() && entry.launcher == launcher && entry.stamp == n.executionFingerprint(launcher, modelExecution{}) && entry.execution.Model == e.Model && entry.execution.Effort == e.Effort && entry.execution.Fingerprint == e.Fingerprint && entry.execution.IsMain == e.IsMain && entry.execution.Interactive == e.Interactive && entry.execution.SupervisionInstructions == e.SupervisionInstructions && entry.execution.Origin == e.Origin && (!e.StyleResolved || entry.execution.StyleInstructions == e.StyleInstructions) {
		p = entry.proxy
	} else {
		proxy, _, _ := n.startCacheWarmWith(id, launcher, "", "", "", c, e, excluded)
		if proxy == nil {
			return env, noop, bindNoop, false
		}
		p = proxy
		fresh = true
	}
	result := maps.Clone(env)
	if result == nil {
		result = map[string]string{}
	}
	result["CLOUD_CODE_URL"] = p.BaseURL()
	upper, lower := addNoProxy(cacheProxyLoopbackNoProxy, func(k string) string {
		if v := result[k]; v != "" {
			return v
		}
		return resources.ProxyEnv[k]
	})
	result["NO_PROXY"], result["no_proxy"] = upper, lower
	// Channel settings override per-worker settings in the companion. Keep both consistent.
	if ch != nil {
		ch.Env = maps.Clone(ch.Env)
		if ch.Env == nil {
			ch.Env = map[string]string{}
		}
		ch.Env["CLOUD_CODE_URL"] = p.BaseURL()
		ch.Env["NO_PROXY"], ch.Env["no_proxy"] = upper, lower
		ch.Rev = agyChannelEnvHash(ch.Env)
	}
	if !fresh {
		return result, noop, bindNoop, false
	}
	bound := false
	release := func() {
		if !bound {
			p.Close()
		}
	}
	bind := func(session string) {
		if session != "" && !bound {
			bound = true
			b.put(session, p, launcher, e, n.executionFingerprint(launcher, modelExecution{}))
		}
	}
	if id != "" {
		bind(id)
	}
	return result, release, bind, fresh && id != ""
}
