{{if eq .Lang "ja"}}指定されたタスクを完全に削除します。id または ids の一方を指定してください（重複を除き最大100件）。削除前の確認は一度です。{{else if eq .Lang "en"}}Permanently delete the requested tasks with one confirmation. Pass either id or ids (up to 100 distinct IDs).{{else}}永久删除用户指定的任务。id 和 ids 二选一（去重后最多 100 条）。删除前只需确认一次。{{end}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "id": {"type": "string"},
    "ids": {"type": "array", "items": {"type": "string"}, "minItems": 1}
  }
}
```
