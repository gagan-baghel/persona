// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => {
 window.matchMedia ??= ((query: string) => ({matches:false,media:query,onchange:null,addEventListener(){},removeEventListener(){},addListener(){},removeListener(){},dispatchEvent:()=>false})) as typeof window.matchMedia;
});
import { InteractionCard } from "./Interactions";
import { getState, reset } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
beforeEach(()=>{
 Object.assign(getState(), { sessions: { m: [{machine_id:"m",session_id:"s",agent:"claude",status:"blocked",state:"needs_you"} as Session]}, interactions:[],answered:{} });
 host=document.createElement("div");document.body.append(host);root=createRoot(host);
});
afterEach(()=>{act(()=>root.unmount());host.remove();reset();});
it.each(["question","screen"] as const)("shows every escalated link on a %s card",(kind)=>{
 const ix:Interaction={id:"linked",machine_id:"m",session_id:"s",kind,
 questions:[{question:"Choose",options:[{label:"Allow"},{label:"Wait"}]}],
 dialog:{question:"Choose",options:[{key:"1",label:"Allow"},{key:"2",label:"Wait"}]},
 delegate:{reason:"Owner choice", links:[{label:"Search change",url:"https://example.com/search"},{label:"API change",url:"https://example.com/api"},{label:"Unsafe",url:"javascript:alert(1)"}]}};
 act(()=>root.render(<InteractionCard ix={ix}/>));
 const links=[...host.querySelectorAll<HTMLAnchorElement>("[data-delegate-links] a")];
 expect(links.map(a=>[a.textContent?.trim(),a.href])).toEqual([["Search change","https://example.com/search"],["API change","https://example.com/api"]]);
 for(const link of links){expect(link.target).toBe("_blank");expect(link.rel).toContain("noopener");}
 act(()=>root.render(<InteractionCard ix={{...ix,delegate:{reason:"Legacy context"}}}/>));
 expect(host.querySelector("[data-delegate-links]")).toBeNull();
});
