import { describe, expect, it } from "vitest";
import { insertPerson, mentionsIn, personAt } from "./lark-people";

const li = { user_id: "ou_1", name: "李雷" };
const han = { user_id: "ou_2", name: "韩梅梅" };
const short = { user_id: "ou_3", name: "李" };

describe("personAt：正在输入的 @名字", () => {
  it("开头、空格后、中文后都算", () => {
    expect(personAt("@李", 2)).toEqual({ start: 0, end: 2, query: "李" });
    expect(personAt("请 @韩", 4)).toEqual({ start: 2, end: 4, query: "韩" });
    expect(personAt("请@韩", 3)).toEqual({ start: 1, end: 3, query: "韩" });
    expect(personAt("看看@", 3)).toEqual({ start: 2, end: 3, query: "" });
  });

  it("邮箱、名字后有空格、光标不在名字末尾都不算", () => {
    expect(personAt("me@example.com", 14)).toBeNull();
    expect(personAt("@李雷 好的", 6)).toBeNull();
    expect(personAt("没有艾特", 4)).toBeNull();
  });
});

describe("insertPerson：选中的人填进去", () => {
  it("换掉 @查询，后面补一个空格，光标放在空格后", () => {
    const text = "请@李 看看";
    const out = insertPerson(text, personAt(text, 3)!, li);
    expect(out.text).toBe("请@李雷 看看");
    expect(out.text.slice(0, out.caret)).toBe("请@李雷 ");
  });

  it("在末尾也补空格", () => {
    const out = insertPerson("@韩", personAt("@韩", 2)!, han);
    expect(out).toEqual({ text: "@韩梅梅 ", caret: 5 });
  });
});

describe("mentionsIn：发出去时还 @ 着谁", () => {
  it("文字里删掉的 @ 不再带上", () => {
    expect(mentionsIn("@李雷 你看下", [li, han])).toEqual([li]);
  });

  it("同一个人选了两次只带一次", () => {
    expect(mentionsIn("@李雷 @李雷", [li, li])).toEqual([li]);
  });

  it("长名字先数：@李雷 不算 @李", () => {
    expect(mentionsIn("@李雷 好", [short, li])).toEqual([li]);
    expect(mentionsIn("@李雷 和 @李", [short, li])).toEqual([short, li]);
  });

  it("没选过的 @名字 不带", () => {
    expect(mentionsIn("@王五 好", [li])).toEqual([]);
  });

  it("统一前导/尾随边界与保护区间：拦截 cc@Name、邮箱、URL、代码、non-CJK 前缀，允许中文/标点与数字 user_id", () => {
    const alice = { user_id: "7000000000000000001", name: "Alice" };
    const aliceFull = { user_id: "ou_synthetic_2", name: "Alice Chen" };

    expect(personAt("cc@Al", 5)).toBeNull();
    expect(personAt("café@Al", 7)).toBeNull();
    expect(personAt("（@Al", 4)).toEqual({ start: 1, end: 4, query: "Al" });
    expect(personAt("：@Al", 4)).toEqual({ start: 1, end: 4, query: "Al" });

    expect(mentionsIn("cc@Alice please check", [alice])).toEqual([]);
    expect(mentionsIn("user@Alice.example.com", [alice])).toEqual([]);
    expect(mentionsIn("café@Alice please check", [alice])).toEqual([]);
    expect(mentionsIn("cafe\u0301@Alice please check", [alice])).toEqual([]);
    expect(mentionsIn("https://example.com/@Alice", [alice])).toEqual([]);
    expect(mentionsIn("https://u@Alice/path", [alice])).toEqual([]);
    expect(mentionsIn("see `@Alice` and [ping @Alice](https://example.com)", [alice])).toEqual([]);
    expect(mentionsIn("[见 [1] @Alice](https://example.com)", [alice])).toEqual([]);
    expect(mentionsIn("[ping @Alice](https://en.wikipedia.org/wiki/Foo_(bar))", [alice])).toEqual([]);
    expect(mentionsIn("```\n@Alice\n```", [alice])).toEqual([]);
    expect(mentionsIn("~~~\n@Alice\n~~~", [alice])).toEqual([]);
    expect(mentionsIn("```@Alice```", [alice])).toEqual([]);
    expect(mentionsIn(`<at user_id="ou_synthetic_1">Alice</at>`, [alice])).toEqual([]);
    expect(mentionsIn("@AliceSmith check", [alice])).toEqual([]);

    expect(mentionsIn("请@Alice今天看下", [alice])).toEqual([alice]);
    expect(mentionsIn("（@Alice）确认一下", [alice])).toEqual([alice]);
    expect(mentionsIn("：@Alice 请确认", [alice])).toEqual([alice]);
    expect(mentionsIn("①@Alice ②@Alice Chen", [alice, aliceFull])).toEqual([alice, aliceFull]);
    expect(mentionsIn("文档看 https://example.com/doc，@Alice看下", [alice])).toEqual([alice]);
    expect(mentionsIn("https://example.com/doc,@Alice", [alice])).toEqual([alice]);
    expect(mentionsIn("```@Alice Chen```\n@Alice 请看下", [alice, aliceFull])).toEqual([alice]);
    expect(mentionsIn("<at-foo> @Alice </at-foo>", [alice])).toEqual([alice]);
    expect(mentionsIn("@Alice Chen 请看下", [alice, aliceFull])).toEqual([aliceFull]);
    expect(mentionsIn("@Alice Chen 和 @Alice 请看下", [alice, aliceFull])).toEqual([alice, aliceFull]);
  });

  it("非围栏保护区扫描在对抗性大输入下保持 O(N) 线性耗时", () => {
    const alice = { user_id: "7000000000000000001", name: "Alice" };
    const t0 = performance.now();
    expect(mentionsIn("[".repeat(16000) + " @Alice", [alice])).toEqual([alice]);
    expect(mentionsIn("[[a]".repeat(4000) + " @Alice", [alice])).toEqual([alice]);
    expect(mentionsIn("<at ".repeat(4000) + " @Alice", [alice])).toEqual([alice]);
    expect(mentionsIn("`" + "a".repeat(16000) + " @Alice", [alice])).toEqual([alice]);
    expect(performance.now() - t0).toBeLessThan(200);
  });
});
