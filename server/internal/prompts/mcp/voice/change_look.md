{{if eq .Lang "en"}}Change how you look on the user's screen: what you wear, or the background behind you. Call it only when the user asks you to look different, with one of the looks variant lists. Once it answers, say in a few words what it says.

```json
{
  "type": "object",
  "properties": {
    "variant": {
      "type": "string",
      "description": "The look to change to"
    }
  },
  "required": ["variant"]
}
```{{else if eq .Lang "ja"}}ユーザーの画面に映るあなたの見た目（身につけるもの、後ろの背景）を変えます。ユーザーに見た目を変えてほしいと頼まれたときだけ、variant に挙げられた見た目のどれかを指定して呼び出してください。答えが返ったら、その内容を短く伝えてください。

```json
{
  "type": "object",
  "properties": {
    "variant": {
      "type": "string",
      "description": "変える先の見た目"
    }
  },
  "required": ["variant"]
}
```{{else}}换你在用户屏幕上的造型：穿戴的东西，或身后的背景。只在用户要你换个样子时调用，variant 取列出的造型之一。有了结果后，按结果用一两句话告诉用户。

```json
{
  "type": "object",
  "properties": {
    "variant": {
      "type": "string",
      "description": "要换成的造型"
    }
  },
  "required": ["variant"]
}
```{{end}}
