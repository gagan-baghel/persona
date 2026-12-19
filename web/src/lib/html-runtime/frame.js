// The display frame's one script (#4215; inlined into the frame by sanitize.ts frameShell, allowed by its nonce). The
// frame is sandboxed with allow-scripts only: an opaque origin, without the app's storage, cookies or DOM, and its CSP
// lets nothing load. The card's own code never runs here. This script draws the operations the page already checked
// (sanitize.ts Sanitizer), with createElement / setAttribute / textContent only, and tells the page what the user did
// (the target's id and the control's state). It takes messages from its parent only, carrying its nonce; a press on a
// link or a submit is stopped here too, though the page never draws an href or a form.
(function () {
  "use strict";
  var me = document.currentScript;
  var N = me.nonce;
  // the body starts empty: this script is all that's in it, and leaves
  me.remove();
  var P = window.parent;
  var D = document;
  var SVG = "http://www.w3.org/2000/svg";
  var create = D.createElement.bind(D);
  var createNS = D.createElementNS.bind(D);
  var createText = D.createTextNode.bind(D);
  var nodes = new Map();
  var ids = new WeakMap();
  var post = function (m) {
    m.n = N;
    P.postMessage(m, "*");
  };
  var reg = function (id, n) {
    nodes.set(id, n);
    ids.set(n, id);
  };
  reg(1, D.documentElement);
  reg(2, D.head);
  reg(3, D.body);

  function prop(el, name, value) {
    try {
      el[name] = value;
    } catch (e) {
      /* not this element's */
    }
  }
  function make(t) {
    if (t[1] === "#text") {
      var tn = createText(String(t[2]));
      reg(t[0], tn);
      return tn;
    }
    var el = t[2] === "svg" ? createNS(SVG, t[1]) : create(t[1]);
    reg(t[0], el);
    var attrs = t[3] || [];
    for (var i = 0; i < attrs.length; i++) {
      try {
        el.setAttribute(attrs[i][0], attrs[i][1]);
      } catch (e) {
        /* not an attribute name */
      }
    }
    var kids = t[4] || [];
    for (var j = 0; j < kids.length; j++) {
      if (kids[j][1] === "#css") el.textContent = String(kids[j][2]);
      else el.appendChild(make(kids[j]));
    }
    var props = t[5] || {};
    for (var k in props) if (Object.prototype.hasOwnProperty.call(props, k)) prop(el, k, props[k]);
    return el;
  }
  var hoverOn = false;
  var hovered = 0;
  function forget(n) {
    var w = D.createTreeWalker(n, 5);
    for (var x = w.currentNode; x; x = w.nextNode()) {
      var id = ids.get(x);
      if (id) {
        if (id === hovered) hovered = 0;
        nodes.delete(id);
      }
    }
  }
  function apply(op) {
    var n = nodes.get(op[1]);
    switch (op[0]) {
      case "t": {
        if (!n) return;
        var before = op[2] ? nodes.get(op[2]) : null;
        n.insertBefore(make(op[3]), before && before.parentNode === n ? before : null);
        return;
      }
      case "r":
        if (n && op[1] > 3) {
          forget(n);
          if (n.parentNode) n.parentNode.removeChild(n);
        }
        return;
      case "a":
        if (!n || n.nodeType !== 1) return;
        try {
          if (op[3] === null) n.removeAttribute(op[2]);
          else n.setAttribute(op[2], op[3]);
        } catch (e) {
          /* not an attribute name */
        }
        return;
      case "d":
        if (n && n.nodeType === 3) n.data = String(op[2]);
        return;
      case "p":
        if (n && n.nodeType === 1) prop(n, op[2], op[3]);
        return;
      case "s":
        if (n && n.nodeType === 1) n.textContent = String(op[2]);
        return;
      case "f":
        // only while the card has the focus already: it never takes it from the rest of the app
        if (n && n.focus && D.hasFocus()) n.focus({ preventScroll: true });
        return;
    }
  }

  function applyTheme(t) {
    if (!t || typeof t !== "object") return;
    if (typeof t.dark === "boolean") {
      var scheme = t.dark ? "dark" : "light";
      D.documentElement.style.colorScheme = scheme;
      var meta = D.querySelector('meta[name="color-scheme"]');
      if (meta) meta.setAttribute("content", scheme);
    }
    var vars = t.vars;
    if (vars && typeof vars === "object") {
      for (var k in vars) {
        if (Object.prototype.hasOwnProperty.call(vars, k) && /^--p-[a-z0-9-]+$/.test(k)) {
          var val = String(vars[k]);
          if (val.length <= 256 && !/[;{}<>\\]|url\s*\(|@import|expression\s*\(|javascript:/i.test(val)) {
            D.documentElement.style.setProperty(k, val);
          }
        }
      }
    }
  }

  window.addEventListener("message", function (e) {
    var m = e.data;
    if (e.source !== P || !m || m.n !== N) return;
    if (m.hover === true) enableHover();
    if (m.theme) applyTheme(m.theme);
    if (m.ops) for (var i = 0; i < m.ops.length; i++) apply(m.ops[i]);
    if (m.bm) {
      var c = nodes.get(m.bm);
      if (c && c.nodeName === "CANVAS" && m.b) {
        var ctx = c.getContext("bitmaprenderer");
        if (ctx) ctx.transferFromImageBitmap(m.b);
        else m.b.close();
      } else if (m.b) m.b.close();
    }
  });

  function idOf(n) {
    for (var x = n; x; x = x.parentNode) {
      var id = ids.get(x);
      if (id) return id;
    }
    return 0;
  }
  function elIdOf(n) {
    var x = n && n.nodeType === 1 ? n : n && n.parentNode;
    return idOf(x);
  }
  function state(el) {
    if (!el || el.nodeType !== 1) return {};
    switch (el.nodeName) {
      case "INPUT":
        return el.type === "checkbox" || el.type === "radio" ? { checked: el.checked, value: el.value } : { value: el.value };
      case "TEXTAREA":
        return { value: el.value };
      case "SELECT":
        return { value: el.value, selectedIndex: el.selectedIndex };
      case "DETAILS":
        return { open: el.open };
    }
    return {};
  }
  function forward(e) {
    var target = elIdOf(e.target);
    if (!target) return;
    var el = nodes.get(target);
    var ev = state(el);
    ev.type = e.type === "focusin" ? "focus" : e.type;
    ev.target = target;
    if (e.type === "click") {
      if (typeof e.button === "number" && e.button >= 0 && e.button <= 2) ev.button = e.button;
      if (e.shiftKey) ev.shiftKey = true;
      if (e.ctrlKey) ev.ctrlKey = true;
      if (e.altKey) ev.altKey = true;
      if (e.metaKey) ev.metaKey = true;
    }
    if (e.type === "keydown") {
      ev.key = e.key;
      if (typeof e.code === "string" && e.code) ev.code = e.code;
      if (e.repeat) ev.repeat = true;
      ev.shiftKey = e.shiftKey;
      ev.ctrlKey = e.ctrlKey;
      ev.altKey = e.altKey;
      ev.metaKey = e.metaKey;
    }
    // Only the fixed display script sees the browser's trusted event.
    if (e.type === "click" && e.isTrusted && e.button === 0) post({ ev: ev, gesture: true });
    else post({ ev: ev });
  }
  function ptrType(e) {
    return e.pointerType === "touch" || e.pointerType === "pen" ? e.pointerType : "mouse";
  }
  function enterTo(target, pt) {
    if (!target || target === hovered) return;
    var prev = hovered;
    hovered = target;
    var ev = { type: "pointerenter", target: target, pointerType: pt };
    if (prev) ev.relatedTarget = prev;
    post({ ev: ev });
  }
  function leaveNow(pt) {
    if (!hovered) return;
    var prev = hovered;
    hovered = 0;
    post({ ev: { type: "pointerleave", target: prev, pointerType: pt } });
  }
  function enableHover() {
    if (hoverOn) return;
    hoverOn = true;
    D.addEventListener("pointerover", function (e) { enterTo(elIdOf(e.target), ptrType(e)); }, true);
    D.addEventListener("pointerout", function (e) {
      var next = e.relatedTarget ? elIdOf(e.relatedTarget) : 0;
      if (!next) leaveNow(ptrType(e));
    }, true);
    D.addEventListener("mouseover", function (e) { enterTo(elIdOf(e.target), "mouse"); }, true);
    D.addEventListener("mouseout", function (e) {
      var next = e.relatedTarget ? elIdOf(e.relatedTarget) : 0;
      if (!next) leaveNow("mouse");
    }, true);
    D.addEventListener("pointerenter", function (e) { enterTo(elIdOf(e.target), ptrType(e)); }, true);
    D.addEventListener("pointerleave", function (e) {
      if (elIdOf(e.target) === hovered && (!e.relatedTarget || !elIdOf(e.relatedTarget))) leaveNow(ptrType(e));
    }, true);
    D.addEventListener("focusout", function (e) {
      var target = elIdOf(e.target);
      if (target) post({ ev: { type: "blur", target: target } });
    }, true);
  }
  D.addEventListener(
    "click",
    function (e) {
      var t = e.target && e.target.closest ? e.target.closest("a, area, form, [type=submit], [type=image]") : null;
      if (t) e.preventDefault();
      forward(e);
    },
    true,
  );
  D.addEventListener("submit", function (e) { e.preventDefault(); }, true);
  ["input", "change", "keydown", "toggle", "focusin"].forEach(function (t) {
    D.addEventListener(t, forward, true);
  });
  // What the card draws decides the frame's height: the body's height (a flow-root, so floats count) goes to the page
  // whenever it changes, once a frame at most. The page holds it between its least and most (ui/HtmlCard.tsx).
  var lastH = -1;
  var asked = false;
  function reportHeight() {
    asked = false;
    var h = Math.ceil(D.body.getBoundingClientRect().height);
    if (h !== lastH) {
      lastH = h;
      post({ h: h });
    }
  }
  if (typeof ResizeObserver === "function") {
    new ResizeObserver(function () {
      if (!asked) {
        asked = true;
        requestAnimationFrame(reportHeight);
      }
    }).observe(D.body);
  }
  post({ ready: true });
})();
