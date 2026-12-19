{{if eq .Lang "ja"}}オーナーの各件の進み具合のまとめを今すぐ始めます。オーナーがタスクや Agent の進み具合、離れていた間に何があったかを尋ねたときに使います。バックグラウンドで読み、メインチャットの先頭にカードを 1 枚置いて、読みながら更新します。オーナーには短く答え、自分でタスクを読まないでください。{{else if eq .Lang "en"}}Start a progress summary of the owner's matters now: use it when the owner asks how their tasks or Agents are going, or what happened while they were away. It reads in the background and puts one card at the top of the main chat, which fills in as it reads. Answer the owner briefly; do not read the tasks yourself.{{else}}现在开始一次进展汇总：主人问各件事、各个 Agent 进展如何，或者离开期间发生了什么时用它。它在后台读，在主对话顶部放一张卡片，边读边更新。简短回复主人即可，不要自己逐个去读任务。{{end}}{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}
```
