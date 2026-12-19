#if DEBUG && os(iOS)
import CryptoKit
import PersonaWire
import SwiftUI

/// Synthetic page for the simulator's -webBundleSample consent / running launch
/// probes. It uses the production client and browser with an in-memory hub.
struct WebBundleSample: View {
    let mode: String

    var body: some View {
        NavigationStack {
            WebBundlePage(client: Self.client(mode), socket: nil, title: "Reading list") { id in
                SettingsForm {
                    ExtensionViewRenderer(view: Self.standard, model: nil, link: .constant(nil))
                }
                .accessibilityIdentifier(id)
            }
        }
    }

    private static let standard = ExtensionView(sections: [
        ExtensionSection(items: [.text(.init(text: "Notes from the coast"))])
    ])

    private static func client(_ mode: String) -> WebBundleClient {
        var api = APIClient(config: ServerConfig(url: URL(string: "https://example.invalid")!, token: "sample"))
        api.extensionsAPI = true
        api.transport = { request in
            if request.path.hasSuffix("/payload") {
                return try JSON.encoder.encode(["entry": .string("index.html"), "html": .string(html),
                                                "digest": .string("d"), "revision": .string("v"),
                                                "assets": .object([:])] as [String: JSONValue])
            }
            if request.path.hasSuffix("/actions/save") {
                return Data(#"{"protected_copy":{"ref":"sampleRef","clear_after_seconds":30},"state":"ignored"}"#.utf8)
            }
            if request.path.hasSuffix("/copy-refs/sampleRef/consume") {
                return Data(#"{"sensitive":true,"text":"sample excerpt","clear_after_seconds":30,"label":"Excerpt","toast":"Copied"}"#.utf8)
            }
            if request.path.hasSuffix("/actions/remove") {
                return Data(#"{"data":"Removed"}"#.utf8)
            }
            let enabled = mode == "running" || request.path.hasSuffix("/authorize")
            let hash = SHA256.hash(data: Data(html.utf8)).map { String(format: "%02x", $0) }.joined()
            return Data("""
            {"identity":{"extension_id":"reading-list","page_id":"home","manager":"sample"},
             "publisher":"Example Studio","provenance":"third_party_signed","tier":"privileged",
             "entry":"index.html","digest":"d","page_revision":"v","activation_id":"active","backend_artifact_digest":"backend",
             "state":"\(enabled ? "enabled" : "reviewed_pending_owner")",
             "grant":{"id":"sample","digest":"d","page_revision":"v","granted_at":"2026-01-01T00:00:00Z"},
             "allowed_queries":["books"],"action_contract":{"allowed_actions":["save","remove","copy"],
             "biometric_actions":["copy"],"biometric_or_confirm_actions":["save"],"confirm_actions":["save"],"destructive_actions":["remove"]},
             "files":[{"path":"index.html","bytes":\(html.utf8.count),"sha256":"\(hash)"}]}
            """.utf8)
        }
        return .init(api: api, route: .init(owner: "reading-list", page: "home", fallback: "library"))
    }

    nonisolated static let html = """
    <!doctype html><meta name="viewport" content="width=device-width, initial-scale=1">
    <style>
      body{font:17px var(--p-font-sans);color:var(--p-ink);background:var(--p-page);margin:24px}
      small{color:var(--p-ink-2)}article{padding:20px;background:var(--p-surface);border-radius:var(--p-radius-card)}
      h2{margin:6px 0 24px}button{font:inherit;border:0;color:var(--p-red);background:var(--p-red-tint);
      padding:10px 16px;border-radius:var(--p-radius-control)}
    </style>
    <h1>Up next</h1><article><small>ESSAYS</small><h2>Notes from the coast</h2>
    <button onclick="persona.ui.action('remove',{book:1}).then(r=>this.textContent=r.data).catch(()=>{})">Remove</button>
    <button onclick="persona.ui.action('save').then(r=>this.textContent=Object.keys(r).sort().map(k=>k+'='+r[k]).join(' '))">Save excerpt</button>
    <button onclick="persona.ui.action('copy').catch(()=>{})">Private excerpt</button></article>
    """
}
#endif
