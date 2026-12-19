"""Replies with commands to put in a terminal (Put in terminal, #24423; docs/web/web.md "Put in terminal").

MOCK_PUT_IN_TERMINAL=1 (with MOCK_HOME_TERMINAL=1 and its MOCK_TERMINAL_* switches, for My terminals): Persona's
conversation ends with a question and a reply that has four code blocks: a one-line bash command, a console block whose
commands carry the `$ ` prompt with a line of output under them, a zsh loop of several lines and a Python one (no
terminal for it). An Agents chat on the server ("Run the docs site", in ~/persona) has the same reply, so Put in terminal
opens a new tab of My terminals in that folder. /mock/say?preset=put_in_terminal&stream=1&upto=N streams a reply with one bash block and leaves it open (its
blocks offer nothing until it is written); without `upto` it finishes. Made-up content.
"""
import os

MODE = os.environ.get("MOCK_PUT_IN_TERMINAL", "")
HELP = ("MOCK_PUT_IN_TERMINAL=1  Persona's conversation and an Agents chat on the server (in ~/persona) end with a reply "
        "with bash, console (prompts and output), multi-line zsh and Python blocks; /mock/say?preset=put_in_terminal streams one "
        "(Put in terminal, #24423)")

QUESTION = "How do I run the docs site on my computer?"
REPLY = """Three steps, in the project's folder.

Install what it needs:

```bash
npm install
```

Then start it from the docs folder:

```console
$ cd docs
$ npm run dev

  Local: http://localhost:5173/
```

If old logs fill the folder, this packs each one first:

```zsh
for f in *.log; do
  gzip "$f"
done
```

The page reads its settings like this, so nothing else needs to change:

```python
print(open("site.json").read())
```"""

STREAMED = """Here is the command to build it once:

```bash
npm run build
```

It writes the site to `dist/`, which you can open in a browser."""

AGENT_SESSION = "a1f3c2d4-0000-4000-8000-000000024423"
AGENT_CWD = "/home/me/persona"
PRESETS = {"put_in_terminal": STREAMED}


def register(d):
    d.help(HELP)
    hub = d.hub
    # Streamed on demand (/mock/say?preset=put_in_terminal&stream=1), whatever the switch.
    hub.SAY_PRESETS.update(PRESETS)
    if MODE != "1":
        return
    hub.ITEMS[hub.ASK1] = hub.ITEMS[hub.ASK1] + [hub.it("user", "text", 2, text=QUESTION), hub.it("assistant", "text", 1, text=REPLY)]
    hub.ITEMS[AGENT_SESSION] = [hub.it("user", "text", 6, text=QUESTION), hub.it("assistant", "text", 5, text=REPLY)]
    hub.SESSIONS.append(hub.sess("server", AGENT_SESSION, "Run the docs site", AGENT_CWD, "done", "unread", "persona", 1,
                                 "put-in-terminal", 24, 5, "If old logs fill the folder…"))
