// @vitest-environment jsdom
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import type { Todo } from "../../lib/todos";
import { machineID } from "../../lib/ids-wire";
import { CriterionSummary } from "./CriterionSummary";
import TaskDeliverables, { registeredTaskArtifacts, closingLinks } from "./TaskDeliverables";
const base: Todo = { id: "demo", title: "Report", created_at: "", updated_at: "" };
describe("core task products", () => {
 it("shows supervisor and Agent products once, using the normal preview and fresh PR facts", () => {
  const file = { kind: "file" as const, machine_id: machineID("box"), path: "/tmp/report.html", label: "Report preview" };
  const todo: Todo = { ...base, agents: [{machine_id:"box",session_id: "agent",linked_at:""}], supervision: { supervisor:"main", done_when:["Report"], criteria:[{criterion:"Report",state:"met",artifacts:[file,{kind:"image",machine_id: machineID("box"),path:"/tmp/preview.png",label:"Screenshot"},{kind:"pr",url:"https://github.com/example/demo/pull/1"}]}], reviews:[{at:"",verdict:"accepted",checks:[{criterion:"Report",met:true,artifacts:[file]}]}]}, pr_status:{url:"https://github.com/example/demo/pull/1",state:"merged",draft:false,checks:"success",review:"approved",conflicts:false,checked_at:new Date().toISOString()} };
  expect(registeredTaskArtifacts(todo)).toHaveLength(3);
  const html=renderToStaticMarkup(<TaskDeliverables todo={todo}/>);
  expect(html.match(/Report preview/g)).toHaveLength(1);
  expect(html).toContain("<img");
  expect(html).toContain("已合入");
  const card=renderToStaticMarkup(<CriterionSummary todo={todo}/>);
  expect(card.match(/data-task-deliverables/g)).toHaveLength(1);
  expect(card).not.toContain("当前核对");
 });
 it("preserves distinct report query strings and case-sensitive paths", () => {
  expect(registeredTaskArtifacts({...base,supervision:{supervisor:"main",criteria:[{criterion:"Report",state:"met",artifacts:[{kind:"url",url:"https://example.com/Report?v=1"},{kind:"url",url:"https://example.com/Report?v=2"},{kind:"url",url:"https://example.com/report?v=1"}]}]}})).toHaveLength(3);
 });
 it("does not trust unsafe closing links or mistake prose for an observed merge", () => {
  expect(closingLinks("https://user:secret@example.com javascript:alert(1) https://github.com/example/demo/pull/1.")).toEqual([{kind:"pr",url:"https://github.com/example/demo/pull/1"}]);
  const html=renderToStaticMarkup(<TaskDeliverables todo={{...base,supervision:{supervisor:"main",criteria:[{criterion:"Report",state:"met",artifacts:[{kind:"file",machine_id: machineID("unrelated"),path:"/tmp/private.html"},{kind:"pr",url:"https://github.com/example/demo/pull/1"}]}]}}}/>);
  expect(html).not.toContain("private.html");
  expect(html).toContain("状态未知");
  expect(html).not.toContain("已合入");
 });
});

it("shows a zero-criteria goal with products without fabricating acceptance progress", () => {
 const goal="Research the levels and wait for my approval.";
 const todo:Todo={...base,agents:[{machine_id:"demo",session_id: "worker",linked_at:""}],goal_review:{text:goal,checked:true,met:true,artifacts:[{kind:"file",machine_id: machineID("demo"),path:"/tmp/report.html",label:"Report preview"},{kind:"image",machine_id: machineID("demo"),path:"/tmp/screenshot.png",label:"Screenshot"}]},supervision:{supervisor:"main",done_when:[],criteria:[],reviews:[{at:"",verdict:"accepted",checks:[]}]}};
 const html=renderToStaticMarkup(<CriterionSummary todo={todo}/>);
 expect(html).toContain('data-task-goal');
 expect(html).toContain("目标");
 expect(html).toContain(goal);
 expect(html).toContain("Report preview");
 expect(html).toContain("<img");
 expect(html).not.toContain("data-criterion-summary");
 expect(html).not.toMatch(/0\/1|1\/1|已满足|当前核对/);
 expect(registeredTaskArtifacts(todo)).toHaveLength(2);
});

it("deduplicates repository snapshots across kind, node and source using the latest observation", () => {
 const url="https://github.com/example/demo/pull/12";
 const artifacts=registeredTaskArtifacts({...base,supervision:{supervisor:"main",criteria:[{criterion:"Delivery",state:"met",artifacts:[
  {kind:"url",url,label:"Old title",machine_id: machineID("old"),observed_at:"2026-11-30T00:00:00Z"},
  {kind:"pr",url:`${url}/?snapshot=1`,label:"Latest title",observed_state:"merged",observed_at:"2026-12-02T00:00:00Z"},
 ]}]}});
 expect(artifacts).toHaveLength(1);
 expect(artifacts[0].label).toBe("Latest title");
 const todo:Todo={...base,supervision:{supervisor:"main",criteria:[{criterion:"Delivery",state:"met",artifacts}]},pr_status:{url,state:"merged",draft:false,checks:"success",review:"approved",conflicts:false,checked_at:"2026-12-02T01:00:00Z"}};
 const html=renderToStaticMarkup(<TaskDeliverables todo={todo}/>);
 expect(html.match(/data-testid="acceptance-pr"/g)).toHaveLength(1);
 expect(html.match(/href="https:\/\/github.com\/example\/demo\/pull\/12"/g)).toHaveLength(1);
 expect(html).not.toContain("状态未知");
 expect(html).not.toContain("Old title");
 expect(html).toContain('dateTime="2026-12-02T01:00:00Z"');
});

it("deduplicates issue links without collapsing distinct report URLs", () => {
 const url="https://github.com/example/demo/issues/42";
 const artifacts=registeredTaskArtifacts({...base,supervision:{supervisor:"main",criteria:[{criterion:"Report",state:"met",artifacts:[{kind:"url",url,machine_id: machineID("first")},{kind:"url",url:`${url}/#comment`,machine_id: machineID("second")}]}]}});
 expect(artifacts).toHaveLength(1);
});
