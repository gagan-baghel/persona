

<persona-context kind="pinned-shared-skills">
{{if eq .Language "ja"}}ユーザーが常時表示するように選んだ共有スキルの概要です。詳しい手順は該当するスキルで確認してください。{{else if eq .Language "zh-Hans"}}以下是用户选择常驻的共享技能摘要。详细步骤请阅读对应技能。{{else}}The user pinned these shared skill summaries. Consult the applicable skill for its full instructions.{{end}}
{{range .Skills}}- {{.Name}} — {{.Summary}}
{{end}}</persona-context>
