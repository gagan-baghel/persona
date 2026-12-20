package nodebrowser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/browsersite"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// A secret fill into a frame of another origin (#30246; docs/extensions/secret-providers.md "Filling a page in the
// browser"). Sign-in forms are often served from another host of the same company inside a frame (a sign-in service
// in the frame of the product's page). The script's process cannot read such a frame and never gets a way to: it
// marks the frame's element, which holds the focus after page.focus, and asks with frame (browserSecretModeJS). The
// node then, from ego processes of its own:
//
//  1. finds the marked frame element in the page and names its frame, and reads the origin of the frame's document
//     from an isolated world of the browser's debugging protocol in that frame (never from its src): frameProbeScript.
//     A frame of another site runs in a renderer of its own, which the page's session does not reach: refused.
//  2. checks that origin as the manager checked the page: an exact https origin on the websites of every item of the
//     call (extension.FillSiteMatches, its public-suffix rule included; never "the same registrable domain"). An
//     older manager sends no websites: refused, as before.
//  3. fills the field focused in that frame, in the same step that checks again that the frame's document is of that
//     exact origin, the top document of the approved site, and the field an enabled <input> of a type the kind allows
//     (frameFillScript): nothing runs between the check and the write. The value is set from the isolated world, as
//     a password manager's extension sets it, never typed, so no other frame that takes the focus meanwhile gets it.
//
// The clearing then reaches every frame the page's session does (clearScript with frames). Every call of the
// debugging protocol makes ego forget the page's snapshot refs, so a script takes a new snapshot (or uses CSS
// targets) after a fill inside a frame.

// fillFrameWorld names the isolated world the node's own processes use in a frame: its globals are not the page's.
const fillFrameWorld = "persona-fill"

// fillFrameID is a frame id as the browser's debugging protocol gives it.
var fillFrameID = lazyre.New(`^[A-Za-z0-9._-]{1,128}$`)

// fillFrameMatches says whether a frame's origin is on one item's websites; an opt-in test against the real ego
// serves its frames over loopback http.
var fillFrameMatches = browsersite.Matches

// frameAllowed says whether origin, a frame's own as the browser reported it, may take this call's values: an exact
// https origin on the websites of every item of the call, as the page itself had to be.
func (f *browserFill) frameAllowed(origin string) bool {
	if o, err := fillSiteOrigin(origin); err != nil || o != origin || len(f.frameSites) == 0 {
		return false
	}
	for _, websites := range f.frameSites {
		if !fillFrameMatches(origin, websites) {
			return false
		}
	}
	return true
}

// fillInFrame fills value into the field focused inside the frame whose element the script marked (req.Nonce): steps
// 1 to 3 above, each refusal an outcome as fillScript prints one.
func (f *browserFill) fillInFrame(ctx context.Context, req fillRequest, value []byte, types []string) (map[string]any, error) {
	if len(f.frameSites) == 0 {
		return map[string]any{"error": "frame"}, nil
	}
	probe, err := runFillScript(ctx, f.bin, frameProbeScript(f.session, req.Label, req.Nonce, f.site))
	if err != nil {
		return nil, err
	}
	if ok, _ := probe["ok"].(bool); !ok {
		return probe, nil
	}
	origin, _ := probe["origin"].(string)
	frame, _ := probe["frame"].(string)
	if !fillFrameID.MatchString(frame) {
		return map[string]any{"error": "frame"}, nil
	}
	if !f.frameAllowed(origin) {
		return map[string]any{"error": "frame_site", "origin": origin}, nil
	}
	script := frameFillScript(f.session, req.Label, frame, f.site, origin, value, types)
	defer clear(script)
	browserFillMemory.SetFrames(f.session, true) // a value may land even when its outcome is lost: clear frames too
	return runFillScript(ctx, f.bin, script)
}

// frameProbeScript finds the frame element marked nonce on page label of session (its document of site, as the top
// document), takes the mark off, and prints {ok, frame, origin} after fillMark: the frame's id and its document's
// origin, read in an isolated world of it; or {error: code, …}.
func frameProbeScript(session, label, nonce, site string) []byte {
	holder := "(() => {\n  const find = (" + fillFindJS + ");\n  const el = find(document, " + jsString(fillTargetAttr) + ", " +
		jsString(nonce) + ");\n  if (el) el.removeAttribute(" + jsString(fillTargetAttr) + ");\n  return el;\n})()"
	var b bytes.Buffer
	b.WriteString("const __mark = " + jsString(fillMark) + ";\n")
	b.WriteString("const __say = (o) => console.log(__mark + JSON.stringify(o));\n")
	b.WriteString("const __in = { nonce: " + jsString(nonce) + ", site: " + jsString(site) + ", targetAttr: " + jsString(fillTargetAttr) +
		", world: " + jsString(fillFrameWorld) + ", holder: " + jsString(holder) + " };\n")
	b.WriteString("try {\n")
	b.WriteString("  const task = await taskSpace(" + jsString(session) + ");\n")
	b.WriteString("  const page = task.page(" + jsString(label) + ");\n")
	b.WriteString(`  const where = await page.evaluate((a) => {
    const find = (` + fillFindJS + `);
    const el = find(document, a.targetAttr, a.nonce);
    if (!el) return { code: "gone" };
    const refuse = (o) => { el.removeAttribute(a.targetAttr); return o; };
    let origin = "", top = "";
    try { origin = el.ownerDocument.location.origin; top = location.origin; } catch (e) {}
    if (origin !== a.site || top !== a.site) return refuse({ code: "site", origin: origin !== a.site ? origin : top });
    if (el.tagName !== "IFRAME" && el.tagName !== "FRAME") return refuse({ code: "element" });
    return { code: "ok" };
  }, __in);
  if (!where || where.code !== "ok") {
    __say({ error: where && where.code || "gone", origin: where && where.origin });
  } else {
    const held = await page.cdp("Runtime.evaluate", { expression: __in.holder, returnByValue: false });
    const node = held && !held.exceptionDetails && held.result && held.result.subtype === "node" ? held.result.objectId : "";
    let frame = "", world = null;
    if (node) {
      try { const d = await page.cdp("DOM.describeNode", { objectId: node }); frame = d && d.node && d.node.frameId || ""; } catch (e) {}
      try { await page.cdp("Runtime.releaseObject", { objectId: node }); } catch (e) {}
    }
    if (frame) {
      // A frame of another site runs in a renderer of its own: the page's session has no such frame.
      try { const w = await page.cdp("Page.createIsolatedWorld", { frameId: frame, worldName: __in.world }); world = w && w.executionContextId; } catch (e) {}
    }
    if (!node) {
      __say({ error: "gone" });
    } else if (!Number.isInteger(world)) {
      __say({ error: "frame" });
    } else {
      const o = await page.cdp("Runtime.evaluate", { expression: "location.origin", contextId: world, returnByValue: true });
      const origin = o && !o.exceptionDetails && o.result && typeof o.result.value === "string" ? o.result.value : "";
      __say({ ok: true, frame, origin });
    }
  }
} catch (e) {
  __say({ error: "failed" });
}
`)
	return b.Bytes()
}

// frameFillJS fills the field focused in a frame's document, run in the node's isolated world of that frame
// (Runtime.callFunctionOn): only when the document is still of the origin the node allowed, the field an enabled
// <input> of an allowed type that takes the whole value. Check and write are one step; the field is marked for the
// clearing before any event runs page code.
const frameFillJS = `function (a) {
  if (location.origin !== a.origin) return { code: "gone" };
  let doc = document, el = doc.activeElement;
  while (el && (el.tagName === "IFRAME" || el.tagName === "FRAME")) {
    let inner = null;
    try { inner = el.contentDocument; } catch (e) {}
    if (!inner) return { code: "frame" };
    doc = inner;
    el = doc.activeElement;
  }
  if (!el || el === doc.body || el === doc.documentElement) return { code: "none" };
  let origin = "";
  try { origin = el.ownerDocument.location.origin; } catch (e) {}
  if (origin !== a.origin) return { code: "frame" };
  if (el.tagName !== "INPUT") return { code: "element" };
  const type = String(el.getAttribute("type") || "text").toLowerCase();
  if (!a.types.includes(type)) return { code: "type", type };
  if (el.disabled || el.readOnly) return { code: "disabled" };
  if (el.maxLength >= 0 && a.n > el.maxLength) return { code: "short" };
  const view = el.ownerDocument.defaultView;
  el.focus();
  Object.getOwnPropertyDescriptor(view.HTMLInputElement.prototype, "value").set.call(el, a.value);
  el.setAttribute(a.attr, "1");
  el.dispatchEvent(new view.Event("input", { bubbles: true, composed: true }));
  el.dispatchEvent(new view.Event("change", { bubbles: true }));
  const focused = el.ownerDocument.activeElement;
  if (focused && focused !== el && "value" in focused) focused.setAttribute(a.attr, "1");
  return { code: el.value.length === a.n ? "ok" : "short" };
}`

// frameFillScript fills value into the field focused in frame (an id frameProbeScript named) of page label of
// session, when the top document is of site and the frame's of origin (frameFillJS); it prints {ok} or {error: code,
// …} after fillMark. The value is only in this script, on the process's stdin; the caller zeroes it.
func frameFillScript(session, label, frame, site, origin string, value []byte, types []string) []byte {
	typesJSON, _ := json.Marshal(types)
	var b bytes.Buffer
	b.WriteString("const __mark = " + jsString(fillMark) + ";\n")
	b.WriteString("const __say = (o) => console.log(__mark + JSON.stringify(o));\n")
	b.WriteString("const __in = { site: " + jsString(site) + ", origin: " + jsString(origin) + ", frame: " + jsString(frame) +
		", types: " + string(typesJSON) + ", attr: " + jsString(fillAttr) + ", world: " + jsString(fillFrameWorld) +
		", fill: " + jsString(frameFillJS) + " };\n")
	b.WriteString("try {\n")
	b.WriteString("  const task = await taskSpace(" + jsString(session) + ");\n")
	b.WriteString("  const page = task.page(" + jsString(label) + ");\n")
	b.WriteString(`  const top = await page.evaluate(() => location.origin);
  let world = null;
  if (top === __in.site) {
    try { const w = await page.cdp("Page.createIsolatedWorld", { frameId: __in.frame, worldName: __in.world }); world = w && w.executionContextId; } catch (e) {}
  }
  if (top !== __in.site) {
    __say({ error: "site", origin: top });
  } else if (!Number.isInteger(world)) {
    __say({ error: "gone" });
  } else {
    const __value = `)
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(string(value)) // a JSON string is a JavaScript string literal; Encode adds a newline
	b.WriteString(`    const r = await page.cdp("Runtime.callFunctionOn", { functionDeclaration: __in.fill, executionContextId: world, returnByValue: true,
      arguments: [{ value: { origin: __in.origin, types: __in.types, attr: __in.attr, value: __value, n: `)
	fmt.Fprintf(&b, "%d", utf16Len(value))
	b.WriteString(` } }] });
    const done = r && !r.exceptionDetails && r.result ? r.result.value : null;
    __say(done && done.code === "ok" ? { ok: true } : { error: done && done.code || "failed", type: done && done.type });
  }
} catch (e) {
  __say({ error: "failed" });
}
`)
	return b.Bytes()
}

// frameClearJS is clearScript's part for frames, inside its loop over the pages (p): every frame the page's session
// reaches, emptied from the node's isolated world in it. A frame it cannot reach is gone (with its fields) or of
// another site (never filled).
var frameClearJS = `    try {
      const tree = await p.cdp("Page.getFrameTree", {});
      const frames = [];
      const walk = (t) => { for (const c of (t && t.childFrames) || []) { if (c && c.frame && c.frame.id) frames.push(c.frame.id); walk(c); } };
      walk(tree && tree.frameTree);
      for (const frameId of frames) {
        let world = null;
        try { const w = await p.cdp("Page.createIsolatedWorld", { frameId, worldName: ` + jsString(fillFrameWorld) + ` }); world = w && w.executionContextId; } catch (e) {}
        if (!Number.isInteger(world)) continue;
        const r = await p.cdp("Runtime.callFunctionOn", { functionDeclaration: ` +
	jsString("function (attr) { const empty = ("+fillEmptyJS+"); return empty(document, attr); }") + `,
          executionContextId: world, arguments: [{ value: ` + jsString(fillAttr) + ` }], returnByValue: true });
        if (!r || r.exceptionDetails || !r.result || typeof r.result.value !== "number") failed++;
        else cleared += r.result.value;
      }
    } catch (e) { failed++; }
`
