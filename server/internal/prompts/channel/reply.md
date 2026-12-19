{{if .Anchor}}{{if eq .Language "日本語"}}後続ターンで結果が出たら、channel_reply にこの依頼の anchor="{{attr .Anchor}}" を指定して元のメッセージに返信してください。{{else if .Language}}For a result ready in a later turn, call channel_reply with this request's anchor="{{attr .Anchor}}" to reply to the original message.{{else}}如果在后续轮次得出结论，请调用 channel_reply 并传入本次请求的 anchor="{{attr .Anchor}}"，回贴到原消息。{{end}}
{{end}}
