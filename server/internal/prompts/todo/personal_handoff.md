{{if eq .Lang "ja"}}<persona-context kind="context" title="個人のやること · {{attr .Title}}" url="">
ユーザーがこのやることをあなたに渡しました。下のデータを参照し、この文脈に続く依頼に答えてください。
{{else if eq .Lang "zh-Hans"}}<persona-context kind="context" title="个人待办 · {{attr .Title}}" url="">
用户把这条个人待办交给你。请参考下面的数据，处理这段上下文之后的请求。
{{else}}<persona-context kind="context" title="Personal to-do · {{attr .Title}}" url="">
The user handed this personal to-do to you. Use the details below to respond to the request after this context.
{{end}}{{ctx .Details}}
</persona-context>
{{.Text}}
