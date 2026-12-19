import{lookup as dnsLookup}from"node:dns/promises";import{readFileSync}from"node:fs";import{Agent as HttpAgent,request as httpRequest}from"node:http";import{Agent as HttpsAgent,request as httpsRequest}from"node:https";import{BlockList,createConnection,isIP}from"node:net";import{join}from"node:path";import{connect as tlsConnect}from"node:tls";import{discoverModels,EFFORT_SUFFIX}from"./models.js";const API_KEY_METHOD="gemini-api-key",SETTINGS='{"modelProvider":"gemini"}',DEFAULT_BASE="https://generativelanguage.googleapis.com",MAX_PAGES=5,unbracket=h=>h.replace(/^\[|\]$/g,"");function settingsProvider(agyDir){try{const value=JSON.parse(readFileSync(join(agyDir,"settings.json"),"utf8"))?.modelProvider;return typeof value=="string"?value.trim().toLowerCase():""}catch{return""}}function geminiKeyMode({env=process.env,agyDir}={}){return(String(env.PERSONA_AGY_MODEL_PROVIDER||"").trim().toLowerCase()||settingsProvider(agyDir))==="gemini"}function redactLog(log,env=process.env){const secrets=new Set,add=k=>{const s=String(k||"").trim();s&&secrets.add(s)};add(env?.GEMINI_API_KEY);const fn=msg=>{if(typeof msg!="string"||!secrets.size)return log(msg);let out=msg;for(const s of secrets)out.includes(s)&&(out=out.split(s).join("***"));return log(out)};return fn.addSecret=add,fn}function modelsUrl(env,pageToken){const base=String(env.GOOGLE_GEMINI_BASE_URL||"").trim().replace(/\/+$/,"")||DEFAULT_BASE,url=new URL(/\/v1(?:beta|alpha)?$/.test(base)?`${base}/models`:`${base}/v1beta/models`);return url.searchParams.set("pageSize","1000"),pageToken&&url.searchParams.set("pageToken",pageToken),url}function noProxyMatch(url,raw){if(!raw)return!1;const host=unbracket(url.hostname).toLowerCase(),port=url.port||(url.protocol==="https:"?"443":"80"),ipVer=isIP(host);for(const entry of raw.split(/[\s,]+/)){const item=entry.trim().toLowerCase();if(!item)continue;if(item==="*")return!0;if(item.includes("/")){if(ipVer){const[net,bitsStr]=item.split("/"),bits=Number(bitsStr);if(isIP(net)===ipVer&&Number.isInteger(bits))try{const bl=new BlockList,fam=ipVer===6?"ipv6":"ipv4";if(bl.addSubnet(net,bits,fam),bl.check(host,fam))return!0}catch{}}continue}let rHost=item,rPort="";if(item.startsWith("[")){const m=/^\[([^\]]+)\](?::(\d+))?$/.exec(item);if(!m)continue;rHost=m[1],rPort=m[2]||""}else if(item.includes(":")&&item.indexOf(":")===item.lastIndexOf(":"))[rHost,rPort]=item.split(":");if(rPort&&rPort!==port)continue;if(rHost.startsWith("*.")&&(rHost=rHost.slice(1)),rHost.startsWith(".")){if(host===rHost.slice(1)||host.endsWith(rHost))return!0}else if(host===rHost||!ipVer&&host.endsWith(`.${rHost}`))return!0}return!1}function proxyUrlFor(url, env) {
  const pick = (...vals) => vals.map(v => String(v || "").trim()).find(Boolean) || ""
  const noProxy = pick(env.no_proxy, env.NO_PROXY)
  if (noProxyMatch(url, noProxy)) return null
  const specific = url.protocol === "https:" ? pick(env.https_proxy, env.HTTPS_PROXY) : pick(env.http_proxy, env.HTTP_PROXY)
  const raw = pick(specific, env.all_proxy, env.ALL_PROXY)
  if (!raw) return null
  try {
    const proxy = new URL(raw.includes("://") ? raw : `http://${raw}`)
    return ["http:", "https:", "socks5:", "socks5h:"].includes(proxy.protocol) && proxy.hostname ? proxy : null
  } catch { return null }
}

function socksAddress(host) {
  const version = isIP(host)
  if (version === 4) return Buffer.from([1, ...host.split(".").map(Number)])
  if (version === 6) {
    // Expand compressed IPv6 and any embedded IPv4 tail into eight network-order words.
    const normalized = host.replace(/(\d+\.\d+\.\d+\.\d+)$/, tail => {
      const bytes = tail.split(".").map(Number)
      return `${((bytes[0] << 8) | bytes[1]).toString(16)}:${((bytes[2] << 8) | bytes[3]).toString(16)}`
    })
    const halves = normalized.split("::"), left = halves[0] ? halves[0].split(":") : []
    const right = halves.length === 2 && halves[1] ? halves[1].split(":") : []
    const words = halves.length === 2 ? [...left, ...Array(8 - left.length - right.length).fill("0"), ...right] : left
    const address = Buffer.alloc(17)
    address[0] = 4
    words.forEach((word, i) => address.writeUInt16BE(parseInt(word, 16), 1 + i * 2))
    return address
  }
  // Hostnames are sent to the proxy, so socks5h never resolves the destination locally.
  const name = Buffer.from(host)
  if (!name.length || name.length > 255) throw Object.assign(new Error("invalid SOCKS hostname"), { code: "EPROXY" })
  return Buffer.concat([Buffer.from([3, name.length]), name])
}

async function socksTunnel(url, signal, proxy) {
  const aborted = () => signal?.reason || Object.assign(new Error("aborted"), { name: "AbortError" })
  if (signal?.aborted) throw aborted()
  let targetHost = unbracket(url.hostname)
  if (proxy.protocol === "socks5:" && !isIP(targetHost)) {
    const resolved = await dnsLookup(targetHost)
    if (signal?.aborted) throw aborted()
    targetHost = resolved.address
  }
  return new Promise((resolve, reject) => {
    if (signal?.aborted) { reject(aborted()); return }
    const username = Buffer.from(decodeURIComponent(proxy.username)), password = Buffer.from(decodeURIComponent(proxy.password))
    const authenticated = username.length > 0 || password.length > 0
    if (authenticated && (!username.length || !password.length || username.length > 255 || password.length > 255)) {
      reject(Object.assign(new Error("invalid SOCKS credentials"), { code: "EPROXY" })); return
    }
    const address = socksAddress(targetHost)
    const port = Buffer.alloc(2)
    port.writeUInt16BE(Number(url.port) || (url.protocol === "https:" ? 443 : 80))
    const socket = createConnection({ host: unbracket(proxy.hostname), port: Number(proxy.port) || 1080 })
    let buffer = Buffer.alloc(0), stage = "greeting", done = false
    const cleanup = () => {
      socket.removeListener("data", onData)
      socket.removeListener("error", fail)
      socket.removeListener("end", onEnd)
      socket.removeListener("close", onEnd)
      signal?.removeEventListener("abort", onAbort)
    }
    const fail = err => {
      if (done) return
      done = true
      cleanup()
      socket.destroy()
      reject(err)
    }
    const protocolError = () => fail(Object.assign(new Error("SOCKS proxy rejected tunnel"), { code: "EPROXY" }))
    const onEnd = () => fail(Object.assign(new Error("SOCKS proxy closed tunnel"), { code: "EPROXY" }))
    const onAbort = () => fail(aborted())
    const onData = chunk => {
      buffer = Buffer.concat([buffer, chunk])
      for (;;) {
        if (stage === "greeting" || stage === "auth") {
          if (buffer.length < 2) return
          const expectedVersion = stage === "auth" ? 1 : 5
          const expectedStatus = stage === "auth" ? 0 : authenticated ? 2 : 0
          if (buffer[0] !== expectedVersion || buffer[1] !== expectedStatus) { protocolError(); return }
          buffer = buffer.subarray(2)
          if (stage === "greeting" && authenticated) {
            stage = "auth"
            socket.write(Buffer.concat([Buffer.from([1, username.length]), username, Buffer.from([password.length]), password]))
          } else {
            stage = "connect"
            socket.write(Buffer.concat([Buffer.from([5, 1, 0]), address, port]))
          }
        } else {
          if (buffer.length < 5) return
          if (buffer[0] !== 5 || buffer[1] !== 0 || buffer[2] !== 0) { protocolError(); return }
          const length = buffer[3] === 1 ? 10 : buffer[3] === 4 ? 22 : buffer[3] === 3 ? 7 + buffer[4] : 0
          if (!length) { protocolError(); return }
          if (buffer.length < length) return
          done = true
          socket.pause()
          cleanup()
          if (buffer.length > length) socket.unshift(buffer.subarray(length))
          resolve(socket)
          return
        }
      }
    }
    socket.on("error", fail).on("end", onEnd).on("close", onEnd).on("data", onData)
    signal?.addEventListener("abort", onAbort, { once: true })
    socket.once("connect", () => { if (!done) socket.write(Buffer.from([5, 1, authenticated ? 2 : 0])) })
  })
}

function proxyFetch(url, { headers, signal }, proxy) {
  return new Promise((resolve, reject) => {
    let done = false
    const finish = (fn, value) => { if (!done) { done = true; fn(value) } }
    const readRes = res => {
      const chunks = []
      res.on("data", chunk => chunks.push(chunk))
      res.on("error", err => finish(reject, err))
      res.on("end", () => {
        const text = Buffer.concat(chunks).toString("utf8")
        finish(resolve, { ok: res.statusCode >= 200 && res.statusCode < 300, status: res.statusCode || 0, json: async () => JSON.parse(text) })
      })
    }
    const requestThroughTunnel = socket => {
      if (signal?.aborted) {
        socket.destroy()
        finish(reject, signal.reason || Object.assign(new Error("aborted"), { name: "AbortError" }))
        return
      }
      const secure = url.protocol === "https:", host = unbracket(url.hostname)
      const agent = secure ? new HttpsAgent() : new HttpAgent()
      // An explicit Agent is required: agent:false would ignore the tunneled createConnection callback.
      agent.createConnection = () => secure ? tlsConnect({ socket, servername: isIP(host) ? undefined : host }) : socket
      const fail = err => { agent.destroy(); socket.destroy(); finish(reject, err) }
      socket.on("error", fail)
      try {
        const req = (secure ? httpsRequest : httpRequest)({ hostname: host, port: Number(url.port) || (secure ? 443 : 80), method: "GET", path: url.pathname + url.search, headers, signal, agent }, res => {
          res.once("end", () => agent.destroy())
          res.once("error", fail)
          readRes(res)
        })
        req.on("error", fail)
        if (!secure) socket.resume()
        req.end()
      } catch (err) { fail(err) }
    }
    if (proxy.protocol === "socks5:" || proxy.protocol === "socks5h:") {
      socksTunnel(url, signal, proxy).then(requestThroughTunnel, err => finish(reject, err))
      return
    }
    const reqFn = proxy.protocol === "https:" ? httpsRequest : httpRequest
    const hostname = unbracket(proxy.hostname), port = Number(proxy.port) || (proxy.protocol === "https:" ? 443 : 80)
    const auth = proxy.username || proxy.password ? { "proxy-authorization": `Basic ${Buffer.from(`${decodeURIComponent(proxy.username)}:${decodeURIComponent(proxy.password)}`).toString("base64")}` } : {}
    if (url.protocol === "http:") {
      const req = reqFn({ hostname, port, method: "GET", path: url.href, headers: { ...headers, host: url.host, ...auth }, signal, agent: false }, readRes)
      req.on("error", err => finish(reject, err))
      req.end()
      return
    }
    const authority = `${url.hostname}:${Number(url.port) || 443}`
    const req = reqFn({ hostname, port, method: "CONNECT", path: authority, headers: { host: authority, ...auth }, signal, agent: false })
    req.on("error", err => finish(reject, err))
    req.on("response", res => {
      res.resume()
      finish(reject, Object.assign(new Error("proxy rejected CONNECT"), { code: "EPROXY" }))
    })
    req.on("connect", (res, socket, head) => {
      if (res.statusCode !== 200) {
        socket.destroy()
        finish(reject, Object.assign(new Error(`proxy CONNECT ${res.statusCode}`), { code: "EPROXY" }))
        return
      }
      if (head?.length) socket.unshift(head)
      requestThroughTunnel(socket)
    })
    req.end()
  })
}
async function gatewayModelNames({env=process.env,timeout=25e3,signal,fetchImpl}={}){const key=String(env.GEMINI_API_KEY||"").trim();if(!key)throw new Error("GEMINI_API_KEY is not set. Set it on the managed agy launcher or companion.");const names=new Set;let pageToken="";for(let page=0;page<MAX_PAGES;page++){const timer=AbortSignal.timeout(timeout),url=modelsUrl(env,pageToken),proxy=fetchImpl?null:proxyUrlFor(url,env),reqOpts={headers:{"x-goog-api-key":key},signal:signal?AbortSignal.any([signal,timer]):timer},res=await(proxy?proxyFetch(url,reqOpts,proxy):(fetchImpl||globalThis.fetch)(url,reqOpts)).catch(err=>{throw new Error(`Gemini provider model list failed: ${err?.cause?.code||err?.code||err?.name||"network error"}`)});if(!res.ok)throw new Error(`Gemini provider model list answered HTTP ${res.status}`);const body=await res.json().catch(()=>({}));for(const model of Array.isArray(body.models)?body.models:[]){const methods=model?.supportedGenerationMethods;if(Array.isArray(methods)&&!methods.some(m=>m==="generateContent"||m==="streamGenerateContent"))continue;for(const rawId of[model?.baseModelId,model?.name]){const id=String(rawId||"").trim().replace(/^models\//,"").trim();id&&names.add(id)}}if(pageToken=typeof body.nextPageToken=="string"?body.nextPageToken:"",!pageToken)break}if(!names.size)throw new Error("Gemini provider returned no models");return names}const served=(names,id)=>names.has(id)||names.has(id.replace(EFFORT_SUFFIX,""));async function discoverProviderModels(bin,{env=process.env,timeout,signal,fetchImpl,discover=discoverModels}={}){const names=await gatewayModelNames({env,timeout,signal,fetchImpl}),key=String(env.GEMINI_API_KEY||"").trim();try{return await discover(bin,{env,timeout,signal,args:["--settings",SETTINGS],keep:id=>served(names,id)})}catch(err){throw key&&String(err?.message).includes(key)&&(err.message=err.message.split(key).join("***")),err}}export{API_KEY_METHOD,proxyUrlFor,discoverProviderModels,gatewayModelNames,geminiKeyMode,redactLog,served};
