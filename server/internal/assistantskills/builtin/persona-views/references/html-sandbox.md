# HTML sandbox

Use an `html` component for a known non-sensitive context only when the platform declares HTML support and
native components cannot express the custom canvas, SVG, or spatial layout. Start with native controls and
`visible` for tabs or filters, graph steps for sequential explanations, and Markdown for static tables, Mermaid,
and LaTeX. In sensitive or unclassified contexts, use a native view or Markdown.

## Appearance

Use only the injected semantic CSS variables for colors, typography, and radii. Follow the skill's v3.5
Borderless Seamless Flat rules. Use whitespace and subtle surfaces, with zero hardcoded hex or RGB colors.
Use `--p-accent` for the active selection, `--p-orange` for a secondary or latency series, `--p-green` for a
positive result, and `--p-ai` for a model highlight. Use the matching tints for subtle highlights and reserve
`--p-red` and `--p-red-tint` for thresholds or critical alerts.

| Role | Supported variables |
| --- | --- |
| Surfaces | `--p-page`, `--p-canvas`, `--p-surface`, `--p-inset`, `--p-hover` |
| Ink and border tokens | `--p-ink`, `--p-ink-2`, `--p-ink-3`, `--p-border`, `--p-border-strong` |
| Semantic and accent colors | `--p-accent`, `--p-accent-ink`, `--p-accent-tint`, `--p-green`, `--p-green-tint`, `--p-orange`, `--p-orange-tint`, `--p-red`, `--p-red-tint`, `--p-ai`, `--p-ai-tint` |
| Fonts and radii | `--p-font-sans`, `--p-font-mono`, `--p-radius-card`, `--p-radius-control` |

Set `height` between 160 and 640 (default 320). Use a responsive layout and keep key content readable without
horizontal scrolling.

## Portable sandbox content

- Make the HTML self-contained and offline. Supported hosts run it when visible and destroy it when it leaves
  view. Use the declared isolated renderer. A normal iframe or readiness timeout gives no such guarantee.
- Give the component a stable `key` if it uses `persona.reply(text)` or `persona.open(url)`. Both calls require
  the host's native confirmation and execute only after the user accepts. The card shares one persistent reply
  across HTML and declarative actions.
- Use ordinary elements, CSS flex or grid, SVG, events, and canvas 2D shapes, text, and gradients. Let CSS handle
  layout. Scripts can change content or style. Do not read layout measurements such as
  `getBoundingClientRect` or `offsetWidth`.
- Embed any image in a `data:` inline `<img>`. Do not call `drawImage`. Keep the page offline and leave tokens,
  cookies, files, and other host data outside the sandbox. Never imitate a sign-in prompt.

This bearing dial simulates a clockwise turn from 35 degrees at 5 degrees per second. The timed playback with
pause and resume needs HTML because the native graph steps are user-driven and there is no animation clock.

```persona-view
{
  "title": "Bearing dial",
  "fallback": "The starting bearing is 35 degrees clockwise from north. During playback it advances 5 degrees per second.",
  "sections": [{
    "items": [{
      "type": "html",
      "key": "bearing",
      "height": 320,
      "html": "<!doctype html><html lang='en'><meta charset='utf-8'><style>body{margin:0;padding:20px;background:var(--p-canvas);color:var(--p-ink);font-family:var(--p-font-sans);font-variant-numeric:tabular-nums}main{display:grid;justify-items:center;gap:20px}svg{width:min(100%,160px);height:auto}.face{fill:var(--p-inset)}.needle{fill:var(--p-accent)}.north{fill:var(--p-ink-2);font-size:9px}p{margin:0}small{color:var(--p-ink-2)}button{background:var(--p-inset);color:var(--p-ink);font-family:var(--p-font-sans);border:0;border-radius:var(--p-radius-control);padding:8px 12px}button:hover{background:var(--p-hover)}</style><main><svg viewBox='0 0 100 100' aria-hidden='true'><circle class='face' cx='50' cy='50' r='49'/><text class='north' x='50' y='15' text-anchor='middle'>N</text><path id='needle' class='needle' d='M 50 21 L 54 53 L 46 53 Z' transform='rotate(35 50 50)'/></svg><p><strong id='bearing'>35</strong> <small>degrees clockwise from north</small></p><button id='play' type='button'>Play</button></main><script>let angle=35,timer=null;const play=document.getElementById('play'),needle=document.getElementById('needle'),bearing=document.getElementById('bearing');function step(){angle=(angle+5)%360;needle.setAttribute('transform','rotate('+angle+' 50 50)');bearing.textContent=String(angle)}play.addEventListener('click',()=>{if(timer===null){timer=setInterval(step,1000);play.textContent='Pause'}else{clearInterval(timer);timer=null;play.textContent='Resume'}});</script></html>"
    }]
  }]
}
```
