{{- $zh := eq .Lang "zh-Hans" -}}
{{- $ja := eq .Lang "ja" -}}
{{if eq .Lang "zh-Hans"}}交付证据（自动核验，未核实不代表通过）：{{else if eq .Lang "ja"}}納品の確認結果（自動確認。未確認は合格に含めません）：{{else}}Delivery evidence (automatic; unverified is not a pass):{{end}}
{{- range .Checks}}
- {{.Kind}}: {{.Status}} — {{if .Verifier}}{{if $zh}}不可信的核验器摘要{{else if $ja}}信頼できない検証ツールの要約{{else}}untrusted verifier summary{{end}} {{printf "%q" .Summary}}
{{- else if not (or $zh $ja)}}{{printf "%q" .Summary}}
{{- else if eq .Reason "no_linked_pr"}}{{if $zh}}此结果未关联 PR。{{else}}この結果に関連付けられた PR はありません。{{end}}
{{- else if eq .Reason "no_code_host"}}{{if $zh}}没有可用的代码托管服务，未核实 PR 状态。{{else}}コードホストを利用できないため、PR の状態は未確認です。{{end}}
{{- else if or (eq .Reason "host_not_connected") (eq .Reason "verifier_not_configured")}}This evidence could not be checked on the code platform.
{{- else if eq .Reason "unsupported_host"}}{{if $zh}}没有代码托管服务能读取该链接，未核实 PR 状态。{{else}}このリンクを読み取れるコードホストがないため、PR の状態は未確認です。{{end}}
{{- else if eq .Reason "pr_state_unknown"}}{{if $zh}}代码托管服务未返回可用的 PR 状态。{{else}}コードホストから有効な PR の状態が返されませんでした。{{end}}
{{- else if eq .Reason "pr_not_merged"}}{{if $zh}}收尾报告写的是 merged=yes，实际 PR 状态为 {{.PRState}}。{{else}}完了報告は merged=yes ですが、PR の状態は {{.PRState}} です。{{end}}
{{- else if eq .Reason "pr_unexpectedly_merged"}}{{if $zh}}收尾报告写的是 merged=no，但 PR 已合并。{{else}}完了報告は merged=no ですが、PR はマージ済みです。{{end}}
{{- else if eq .Reason "pr_closed_unmerged"}}{{if $zh}}PR 已关闭，未发现合并记录。{{else}}PR はクローズされ、マージは確認できませんでした。{{end}}
{{- else if eq .Reason "pr_observed"}}{{if $zh}}PR 状态为 {{.PRState}}。{{if ne .PRState "merged"}}尚未合并。{{end}}{{else}}PR の状態は {{.PRState}} です。{{if ne .PRState "merged"}}まだマージされていません。{{end}}{{end}}
{{- else if eq .Reason "no_commit_claim"}}{{if $zh}}此结果未提供提交 SHA。{{else}}この結果にコミット SHA の記載はありません。{{end}}
{{- else if eq .Reason "commit_missing"}}{{if $zh}}任务工作区中未找到所述提交 {{.Commit}}。{{else}}作業ディレクトリに報告されたコミット {{.Commit}} が見つかりません。{{end}}
{{- else if eq .Reason "commit_exists"}}{{if $zh}}提交 {{.Commit}} 存在，{{if $.HasPR}}与关联 PR 的头提交或合并提交一致。{{else}}没有关联的 PR 版本可供比对。{{end}}{{else}}コミット {{.Commit}} は存在します。{{if $.HasPR}}関連 PR の先頭コミットまたはマージコミットと一致します。{{else}}比較できる関連 PR のリビジョンはありません。{{end}}{{end}}
{{- else if eq .Reason "commit_not_pr_revision"}}{{if $zh}}提交 {{.Commit}} 存在，但与关联 PR 的头提交和合并提交都不符。{{else}}コミット {{.Commit}} は存在しますが、関連 PR の先頭コミットにもマージコミットにも一致しません。{{end}}
{{- else if or (eq .Reason "commit_pr_head_unavailable") (eq .Reason "commit_pr_unavailable") (eq .Reason "commit_pr_read_failed")}}{{if $zh}}提交 {{.Commit}} 存在，但未获取到 PR 版本，无法比对。{{else}}コミット {{.Commit}} は存在しますが、PR のリビジョンを取得できず比較できませんでした。{{end}}
{{- else if eq .Reason "gate_claim_not_pr_revision"}}{{if $zh}}所述提交与 PR 的头提交和合并提交都不符，其他 SHA 的检查结果无法证明本次交付。{{else}}報告されたコミットは PR の先頭コミットにもマージコミットにも一致しません。別の SHA の検証結果ではこの納品を確認できません。{{end}}
{{- else if eq .Reason "gate_pr_head_unavailable"}}{{if $zh}}未获取到 PR 的头提交，无法比对所述提交，未核实检查状态。{{else}}PR の先頭コミットを取得できず、報告されたコミットと比較できないため、検証状況は未確認です。{{end}}
{{- else if or (eq .Reason "gate_commit_unverified") (eq .Reason "no_commit")}}{{if $zh}}没有可信的目标提交，未核实检查状态。{{else}}検証対象のコミットを特定できないため、検証状況は未確認です。{{end}}
{{- else if eq .Reason "no_repository"}}{{if $zh}}无法从 PR 链接识别仓库，未核实检查状态。{{else}}PR リンクからリポジトリを特定できないため、検証状況は未確認です。{{end}}
{{- else if and (eq .Kind "commit") (eq .Reason "no_node")}}{{if $zh}}没有可用的任务节点，未核实提交 {{.Commit}}。{{else}}タスクのノードを利用できないため、コミット {{.Commit}} は未確認です。{{end}}
{{- else if and (eq .Kind "gate") (eq .Reason "no_node")}}{{if $zh}}没有可用的任务节点，未核实检查状态。{{else}}タスクのノードを利用できないため、検証状況は未確認です。{{end}}
{{- else}}{{printf "%q" .Summary}}{{end}}
{{- with .Source}} [{{if $zh}}来源{{else if $ja}}出典{{else}}source{{end}}: {{printf "%q" .}}]{{end}}
{{- with .Output}} [{{if $zh}}不可信的核验器输出{{else if $ja}}信頼できない検証ツールの出力{{else}}untrusted verifier output{{end}}: {{printf "%q" .}}]{{end}}
{{- end}}
