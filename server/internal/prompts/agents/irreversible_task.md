{{- if eq .Language "日本語" -}}
実行前に、対象・範囲・影響が承認された計画と一致することを確認する。変更があれば作業を止め、責任者に報告し、新しい計画への承認を待つ。
{{- else if .Language -}}
Before acting, verify that the targets, scope, and effects still match the approved plan. If anything changes, stop, report the difference to your supervisor, and wait for approval of a new plan.
{{- else -}}
执行前核对对象清单、范围和后果是否仍与已批准的计划一致。发现变化就停下，向主管报告差异，等待用户确认新计划。
{{- end -}}
