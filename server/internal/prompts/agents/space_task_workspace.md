{{if eq .Language "日本語"}}このタスクの作業ディレクトリは Space 本体とは別の管理ディレクトリです。Space の指示ファイル、会話履歴、プロジェクト記憶は読み込まれません。
Space のデータ root: `{{.SpaceDir}}`
{{if .TargetDir}}成果物の保存先: `{{.TargetDir}}`{{end}}
{{if .Readonly}}読み取り専用タスクです。Space 内のユーザーファイルを読めますが、Space 内には書き込まないでください。成果は返信するか、管理作業ディレクトリ内に置いてください。{{else}}成果物は {{if .TargetDir}}上記の保存先{{else}}Space 内のユーザー向けサブディレクトリ{{end}}に保存してください。{{end}}
`CLAUDE.md`、`AGENTS.md`、`SPACE.md`、`.space/`、`.claude/` は変更しないでください。これらは Space の管理情報です。
{{else if .Language}}This task runs in a managed directory sibling to the Space, so it does not load the Space's assistant instructions, conversation history or project memory.
Space data root: `{{.SpaceDir}}`
{{if .TargetDir}}Deliverable directory: `{{.TargetDir}}`{{end}}
{{if .Readonly}}This is read-only work. You may read the Space's user files but must not write into the Space; answer directly or keep temporary work in the managed cwd.{{else}}Put deliverables where the Space's user and assistant can see them{{if .TargetDir}}: the deliverable directory above{{else}}, in a user-visible subdirectory of the Space{{end}}.{{end}}
Do not modify `CLAUDE.md`, `AGENTS.md`, `SPACE.md`, `.space/` or `.claude/`; those are Space-managed control files.
{{else}}本任务的运行目录与 Space 目录同级隔离，不会加载 Space 助手的指令、会话历史或项目记忆。
Space 数据根目录：`{{.SpaceDir}}`
{{if .TargetDir}}成果保存目录：`{{.TargetDir}}`{{end}}
{{if .Readonly}}这是只读任务：可以读取 Space 中的用户文件，但不要写回 Space；结论直接回复，临时文件放在受管运行目录。{{else}}请把成果保存到 Space 中用户和空间助手可见的位置{{if .TargetDir}}，即上面的成果保存目录{{end}}。{{end}}
不要修改 `CLAUDE.md`、`AGENTS.md`、`SPACE.md`、`.space/` 或 `.claude/`，它们是 Space 的系统管理文件。
{{end}}
