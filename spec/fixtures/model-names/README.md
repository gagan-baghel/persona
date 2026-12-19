# model-names

How every client names a model (#26534): the name a person reads for a model id, the context window its id carries,
and whether the model that answered is the one picked.

- `display`: `[id, name, context]`. `name` is the id as people read it, without where it runs (a gateway's route,
  Bedrock's region and vendor, Vertex's `@date`, a snapshot's date stamp) and without its context-window marker;
  `context` is what that marker says (`"1M"`), `""` when there is none. Requests always carry the raw id. A name given
  instead of an id (Claude Code's confirmation, a stored switch: "`seed Lite`", "Opus (1M context)") is read without
  its wrapping, and a name's "(1M context)" is its context.
- `same`: `[picked, answered, same]`. Whether a reply written by `answered` (what the transcript or gateway reported)
  ran the model `picked`. A reply that did not is said on that reply ("Answered by X (you picked Y)"). Compared by what
  each names, never by text: any case and separators, an id and the name it reads as.

Checked by the hub (`server/internal/modelname`: `Display`, `ContextSize`, `Same`) and the web
(`web/src/lib/model-display.test.ts`). A new client implements the same file before it names a model.
