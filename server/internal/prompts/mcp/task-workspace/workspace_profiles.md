{{if eq .Lang "ja"}}今後のタスクワークスペースの名前付けルールと、既存の作業場所を優先するか新規作成を優先するかを確認します。edit を指定すると、変更前に本人の確認を求めます。省略したルールは保持し、null を指定したルールは既定値に戻します。{{else if eq .Lang "en"}}Read the naming rules and independent-workspace preference for future tasks. Pass edit to ask the owner to approve a change. Omit rules to keep them and use null on an individual rule to restore its default. Read the current rules first so they can be restored.{{else}}读取之后的任务所用的命名规则和独立工作区偏好。提供 edit 可请用户确认修改。省略某条规则会保留它，设为 null 会恢复该条规则的默认值。先读取当前配置，以便恢复。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "edit": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "workspace_rules": {
          "type": ["object", "null"],
          "additionalProperties": false,
          "properties": {
            "base_directory": {"type": ["string", "null"]},
            "task_directory_template": {"type": ["string", "null"]},
            "branch_template": {"type": ["string", "null"]}
          }
        },
        "task_workspace_preference": {"type": "string", "enum": ["prefer-existing", "prefer-new"]}
      }
    }
  }
}
```
