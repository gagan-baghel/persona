{{if eq .Lang "zh-Hans"}}按不区分大小写的字面查询搜索所有者发布的规矩。省略 scope 会同时查询项目和主题。用 kb_agent_read 读取 paths 中的规矩。启用扩展结果时，rule 表示规矩；启用摘要搜索时，background 附带可能过时的摘要正文及更新时间，优先级低于规矩。truncated 表示结果只覆盖部分内容。{{else if eq .Lang "ja"}}オーナーが公開したルールを大文字と小文字を区別せず文字列で検索します。scope を省略するとプロジェクトとトピックの両方を検索します。paths のルールは kb_agent_read で読みます。拡張結果の rule はルールを示します。要約検索がオンの場合、background には古くなっている可能性のある要約本文と更新日時が付き、作業ルールが優先されます。truncated は一部のみを検索したことを示します。{{else}}Search the owner's published rules by case-insensitive literal query. Without scope, search both projects and topics. Read paths with kb_agent_read. When extended results are enabled, rule identifies a published note. When summary search is on, background includes generated text and its update time. It can be outdated and ranks below rules. A truncated result covers only part of the collection.{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["query"],
  "properties": {
    "query": {"type": "string"},
    "scope": {"type": "string", "enum": ["projects", "topics"]}
  }
}
```
