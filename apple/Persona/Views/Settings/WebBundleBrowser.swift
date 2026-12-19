#if os(iOS)
import WebKit
import PersonaWire

/// This handler exists only in a private content world. Guest code can ask
/// for a call but cannot set the gesture flag or reach a native handler.
@MainActor final class WebBundleBrowser: NSObject, WKURLSchemeHandler, WKNavigationDelegate, WKUIDelegate,
                                         WKScriptMessageHandlerWithReply {
    private static let world = WKContentWorld.world(name: "PersonaExtension")
    private static let handler = "extensionUI"
    private static let policy = """
    default-src 'none'; script-src 'unsafe-inline' persona-sealed:; style-src 'unsafe-inline' persona-sealed:; \
    img-src data: blob: persona-sealed:; font-src data: persona-sealed:; connect-src persona-sealed:; \
    frame-src 'none'; worker-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'
    """
    private let entry: URL
    private var files: [String: WebBundleFiles.Asset]
    private var started = false
    private weak var session: WebBundleSession?
    private var theme: HTMLThemeTokens
    private(set) weak var web: WKWebView?

    init(snapshot: WebBundleFiles, session: WebBundleSession, theme: HTMLThemeTokens) {
        self.session = session
        self.theme = theme
        files = snapshot.files
        entry = URL(string: "\(OfflineHTMLSandbox.scheme)://page/")!.appending(path: snapshot.entry)
    }

    func makeView(rules: WKContentRuleList) -> WKWebView {
        let config = OfflineHTMLSandbox.configuration()
        config.setURLSchemeHandler(self, forURLScheme: OfflineHTMLSandbox.scheme)
        let content = config.userContentController
        content.add(rules)
        content.addScriptMessageHandler(self, contentWorld: Self.world, name: Self.handler)
        content.addUserScript(WKUserScript(source: Self.relay, injectionTime: .atDocumentStart,
                                           forMainFrameOnly: true, in: Self.world))
        content.addUserScript(WKUserScript(source: Self.bridge + "\n" + theme.liveSyncScript,
                                           injectionTime: .atDocumentStart, forMainFrameOnly: true))
        let view = WKWebView(frame: .zero, configuration: config)
        web = view
        view.uiDelegate = self
        view.navigationDelegate = self
        view.allowsLinkPreview = false
        view.allowsBackForwardNavigationGestures = false
        view.isOpaque = false
        view.backgroundColor = .clear
        view.scrollView.backgroundColor = .clear
        view.load(URLRequest(url: entry))
        return view
    }

    func sync(_ tokens: HTMLThemeTokens) {
        guard tokens != theme else { return }
        theme = tokens
        web?.evaluateJavaScript(tokens.liveSyncScript)
    }

    func invalidate() { web?.evaluateJavaScript("window.__personaInvalidate()") }

    func close() {
        session = nil
        files.removeAll()
        guard let web else { return }
        self.web = nil
        let controller = web.configuration.userContentController
        controller.removeScriptMessageHandler(forName: Self.handler, contentWorld: Self.world)
        controller.removeAllUserScripts()
        web.stopLoading()
        web.navigationDelegate = nil
        web.uiDelegate = nil
        web.removeFromSuperview()
        web.loadHTMLString("", baseURL: nil)
    }

    func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
        guard let url = task.request.url, url.host == "page", task.request.httpMethod == "GET",
              let asset = files[String(url.path().dropFirst())] else {
            task.didFailWithError(URLError(.resourceUnavailable))
            return
        }
        let headers = ["Content-Type": asset.mime, "Content-Security-Policy": Self.policy,
                       "Cache-Control": "no-store", "Access-Control-Allow-Origin": "*",
                       "X-Content-Type-Options": "nosniff", "X-DNS-Prefetch-Control": "off"]
        task.didReceive(HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: headers)!)
        task.didReceive(asset.data)
        task.didFinish()
    }

    func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {} // Synchronous memory reads only.

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
        guard !started, action.targetFrame?.isMainFrame == true, !action.shouldPerformDownload,
              action.request.url == entry else { return .cancel }
        started = true
        return .allow
    }

    func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration,
                 for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? { nil }

    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters,
                 initiatedByFrame frame: WKFrameInfo) async -> [URL]? { nil }

    func webView(_ webView: WKWebView, decideMediaCapturePermissionsFor origin: WKSecurityOrigin,
                 initiatedBy frame: WKFrameInfo, type: WKMediaCaptureType) async -> WKPermissionDecision { .deny }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        session?.rendering = false
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        session?.fail()
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) { session?.fail() }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage,
                               replyHandler: @escaping @MainActor (Any?, String?) -> Void) {
        guard let session, message.webView === web, message.frameInfo.isMainFrame,
              let body = message.body as? String else { replyHandler(nil, "denied"); return }
        session.handle(body, reply: replyHandler)
    }

    /// Only the isolated world sees the actual click while it is being dispatched.
    /// eventPhase returns to NONE immediately after synchronous handlers finish.
    private static let relay = #"""
    (() => {
      let click;
      addEventListener("click", event => {
        click = event.isTrusted && navigator.userActivation.isActive ? event : undefined;
      }, true);
      addEventListener("persona-request", async event => {
        if (typeof event.detail !== "string" || event.detail.length > \#(WebBundleLimits.queryRequestBytesMost)) return;
        const {id, request} = JSON.parse(event.detail);
        if (!Number.isSafeInteger(id)) return;
        let result;
        try {
          const gesture = !!click && click.eventPhase !== Event.NONE;
          if (request.kind !== "query") {
            if (!gesture) throw Error();
            click = undefined;
          }
          result = await webkit.messageHandlers.extensionUI.postMessage(JSON.stringify({request, gesture}));
        } catch {}
        dispatchEvent(new CustomEvent("persona-response", {detail:JSON.stringify({id, result})}));
      });
    })();
    """#

    private static let bridge = #"""
    (() => {
      // Peer connections do not use fetch and have no role in an offline page.
      for (const name of ["RTCPeerConnection", "webkitRTCPeerConnection"])
        Object.defineProperty(window, name, {value:undefined, configurable:false, writable:false});
      const pending = new Map(), themes = new Set(), invalidations = new Set();
      let sequence = 0, current;
      function subscribe(set, callback) {
        if (typeof callback !== "function") throw TypeError();
        set.add(callback);
        return () => set.delete(callback);
      }
      function notify(set, value) {
        for (const listener of set) { try { listener(value); } catch {} }
      }
      Object.defineProperty(window, "__personaNotifyHostContext", {value: context => {
        current = Object.freeze({dark: context.theme === "dark", vars: Object.freeze(context.variables)});
        notify(themes, current);
      }});
      Object.defineProperty(window, "__personaInvalidate", {
        value: () => notify(invalidations, Object.freeze({topic:"ui.invalidate"}))
      });
      addEventListener("persona-response", event => {
        const {id, result} = JSON.parse(event.detail);
        const entry = pending.get(id);
        if (!entry) return;
        pending.delete(id);
        if (result === undefined) entry.reject(Error("denied"));
        else entry.resolve(JSON.parse(result));
      });
      function call(request) {
        return new Promise((resolve, reject) => {
          const id = ++sequence, detail = JSON.stringify({id, request});
          if (detail.length > \#(WebBundleLimits.queryRequestBytesMost)) throw RangeError();
          pending.set(id, {resolve, reject});
          dispatchEvent(new CustomEvent("persona-request", {detail}));
        });
      }
      const query = (name, params) => call({kind:"query", name, params});
      const action = (name, params) => call({kind:"action", name, params});
      const copy = (text, options) => call({kind:"copy", text, seconds: options?.clearAfterSeconds});
      const theme = Object.freeze({
        get dark() { return current.dark; }, get vars() { return current.vars; }, get tokens() { return current.vars; },
        subscribe: callback => subscribe(themes, callback)
      });
      const events = Object.freeze({subscribe: (type, callback) => {
        if (type !== "ui.invalidate") throw TypeError();
        return subscribe(invalidations, callback);
      }});
      Object.defineProperty(window, "persona", {value:Object.freeze({
        ui:Object.freeze({query, action}), copy, theme, events,
        data:Object.freeze({query}), actions:Object.freeze({invoke:action}), clipboard:Object.freeze({copy}),
        invokeAction:(name, payload = {}) => call({kind:"action", name, payload}).catch(() => false)
      })});
    })();
    """#
}
#endif
