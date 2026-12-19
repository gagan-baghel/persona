package persona.feature.chat

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PanesResponse
import java.util.concurrent.atomic.AtomicInteger

class PutInTerminalLogicTest {
    @Test
    fun shellFenceLanguagesMatchPosixAndFishOnly() {
        for (lang in listOf("bash", "sh", "zsh", "fish", "shell", "console", "shell-session", "shellsession", "terminal", "Bash", "SH", " Zsh ")) {
            assertTrue("Expected shell fence: $lang", isShellFenceLanguage(lang))
        }
        for (lang in listOf("", "powershell", "ps1", "python", "js", "text", "bat", "cmd", "nushell", "sql", "json")) {
            assertFalse("Expected non-shell fence: $lang", isShellFenceLanguage(lang))
        }
    }

    @Test
    fun offersPutInTerminalRequiresEveryPrecondition() {
        val all = PutInTerminalOfferFacts(hubSupported = true, fullDevice = true, settingEnabled = true, capableCount = 1)
        assertTrue(offersPutInTerminal(all))
        assertFalse(offersPutInTerminal(all.copy(hubSupported = false)))
        assertFalse(offersPutInTerminal(all.copy(fullDevice = false)))
        assertFalse(offersPutInTerminal(all.copy(settingEnabled = false)))
        assertFalse(offersPutInTerminal(all.copy(capableCount = 0)))
    }

    @Test
    fun prepareTerminalTextStripsTrailingNewlinesAndControlChars() {
        assertEquals(PreparedTerminalText.Ready("git status", 1), prepareTerminalText("git status\n", "bash"))
        assertEquals(PreparedTerminalText.Ready("  ls -la", 1), prepareTerminalText("\n\n  ls -la  \n\n\n", "sh"))
        assertEquals(PreparedTerminalText.Ready("cd app\nnpm test", 2), prepareTerminalText("cd app\r\nnpm test\r\n", "bash"))
        assertEquals(PreparedTerminalText.Ready("a\nb", 2), prepareTerminalText("a\rb\r", "bash"))

        for (raw in listOf("x\n", "x\r\n", "x\r", "x\n\n", "x \n \n")) {
            val out = prepareTerminalText(raw, "zsh") as PreparedTerminalText.Ready
            assertFalse("Must never end with CR/LF for $raw", out.text.endsWith('\n') || out.text.endsWith('\r'))
        }

        val raw = "echo \u001b[31mred\u001b[0m\u0007\u0000\tdone\u007f\u009b2J\u0008\nls"
        assertEquals(PreparedTerminalText.Ready("echo [31mred[0m\tdone2J\nls", 2), prepareTerminalText(raw, "zsh"))

        // Cannot inject ESC[201~ to prematurely close a bracketed paste and execute subsequent lines.
        val injected = prepareTerminalText("ls\u001b[201~\nrm -rf x", "zsh") as PreparedTerminalText.Ready
        assertFalse(injected.text.contains('\u001b'))
    }

    @Test
    fun prepareTerminalTextConvertsSingleLineTabsToSpacesButKeepsMultilineTabs() {
        assertEquals(
            PreparedTerminalText.Ready("for f in a b; do echo \$f; done", 1),
            prepareTerminalText("for f in a b;\tdo echo \$f; done\n", "bash"),
        )
        assertEquals(
            PreparedTerminalText.Ready("cat <<-EOF\n\thi\n\tEOF", 3),
            prepareTerminalText("cat <<-EOF\n\thi\n\tEOF", "zsh"),
        )
    }

    @Test
    fun prepareTerminalTextExtractsConsolePromptsAndDropsOutputAndComments() {
        assertEquals(
            PreparedTerminalText.Ready("npm install\nnpm test", 2),
            prepareTerminalText("\$ npm install\n\$ npm test\n", "console"),
        )
        assertEquals(
            PreparedTerminalText.Ready("brew update", 1),
            prepareTerminalText("% brew update\n", "shell-session"),
        )
        assertEquals(
            PreparedTerminalText.Ready("apt update\napt install -y curl", 2),
            prepareTerminalText("# apt update\n# apt install -y curl\n", "shellsession"),
        )
        assertEquals(
            PreparedTerminalText.Ready("for f in *; do\n  echo \$f\ndone", 3),
            prepareTerminalText("\$ for f in *; do\n>   echo \$f\n> done\n", "console"),
        )
        assertEquals(
            PreparedTerminalText.Ready("cd app\nmake", 2),
            prepareTerminalText("\$ cd app\n\n\$ make\n", "console"),
        )
        assertEquals(
            PreparedTerminalText.Ready("node --version", 1),
            prepareTerminalText("\$ node --version\nv20.1.0\n", "console"),
        )
        assertEquals(
            PreparedTerminalText.Ready("cd docs\nnpm run dev", 2),
            prepareTerminalText("\$ cd docs\n\$ npm run dev\n\n> docs@1.0.0 dev\n> vite\n\n  Local: http://localhost:5173/\n", "console"),
        )
        assertEquals("ls", withoutShellPrompts("> quoted\n\$ ls"))

        // `# ` beside `$ ` prompts is a comment, never a root command.
        assertEquals(
            PreparedTerminalText.Ready("ls\nrm -rf build", 2),
            prepareTerminalText("\$ ls\n# clean up old builds\n\$ rm -rf build\n", "console"),
        )
        assertEquals(
            PreparedTerminalText.Ready("npm install", 1),
            prepareTerminalText("# install deps\n\$ npm install\n", "console"),
        )

        // `# ` over bare commands is kept as written, as is a promptless console block.
        assertEquals(
            PreparedTerminalText.Ready("# install\nnpm install", 2),
            prepareTerminalText("# install\nnpm install\n", "console"),
        )
        assertEquals(
            PreparedTerminalText.Ready("npm install\nnpm test", 2),
            prepareTerminalText("npm install\nnpm test\n", "console"),
        )

        // Prompts are stripped only in console/session fences, not plain bash.
        assertEquals(PreparedTerminalText.Ready("\$ ls", 1), prepareTerminalText("\$ ls\n", "bash"))
        assertEquals(PreparedTerminalText.Ready("\$HOME/bin/run", 1), prepareTerminalText("\$HOME/bin/run\n", "console"))
    }

    @Test
    fun prepareTerminalTextRefusesEmptyAndOver16KbUtf8() {
        assertEquals(PreparedTerminalText.Refused(PrepareRefusal.Empty), prepareTerminalText("\n\n", "bash"))
        assertEquals(PreparedTerminalText.Refused(PrepareRefusal.Empty), prepareTerminalText("\u001b\u0007\n", "bash"))
        assertEquals(PreparedTerminalText.Refused(PrepareRefusal.Empty), prepareTerminalText("\$ \n", "console"))

        val exact = "a".repeat(PUT_IN_TERMINAL_LIMIT_BYTES)
        assertEquals(PreparedTerminalText.Ready(exact, 1), prepareTerminalText(exact, "bash"))
        assertEquals(
            PreparedTerminalText.Refused(PrepareRefusal.TooLong),
            prepareTerminalText("a".repeat(PUT_IN_TERMINAL_LIMIT_BYTES + 1), "bash"),
        )
        assertEquals(
            PreparedTerminalText.Refused(PrepareRefusal.TooLong),
            prepareTerminalText("é".repeat(PUT_IN_TERMINAL_LIMIT_BYTES / 2 + 1), "bash"),
        )
    }

    @Test
    fun shellProgramNormalization() {
        assertEquals("zsh", shellProgramOf("-zsh"))
        assertEquals("bash", shellProgramOf("/bin/bash"))
        assertEquals("fish", shellProgramOf(" Fish "))
        assertEquals("", shellProgramOf(null))
        assertTrue(atShellPrompt("-zsh"))
        assertTrue(atShellPrompt("/bin/bash"))
        assertFalse(atShellPrompt("vim"))
        assertTrue(takesMultilinePaste("zsh"))
        assertTrue(takesMultilinePaste("fish"))
        assertFalse(takesMultilinePaste("bash"))
        assertFalse(takesMultilinePaste("sh"))
    }

    private fun pane(
        id: String,
        workspaceId: String = "w9",
        foreground: String? = null,
        agent: String? = null,
        sessionId: String? = null,
    ) = PaneItem(
        pane = id,
        terminal = "pane:$id",
        tabId = id.replace(":p", ":t"),
        workspaceId = workspaceId,
        agent = agent,
        sessionId = sessionId,
        foreground = foreground,
    )

    private fun listing(panes: List<PaneItem>, home: Boolean = true, kind: String = "herdr"): PanesResponse =
        PanesResponse(
            hosts = listOf(
                PaneHost(
                    kind = kind,
                    stream = true,
                    control = true,
                    newTab = true,
                    abilities = PaneAbilities(homeSpace = home),
                    workspaces = buildList {
                        add(PaneSpace(id = "w1", label = "app"))
                        if (home) add(PaneSpace(id = "w9", label = "Persona ~/", role = "home"))
                    },
                    panes = panes,
                ),
            ),
        )

    @Test
    fun selectPutTargetForAgentChatStaysOnAgentsComputer() {
        val computers = listOf(PutTargetComputer("a", online = true), PutTargetComputer("b", online = true))

        // Always opens a new tab in the Agent's folder, never reusing another shell even if recent.
        assertEquals(
            PutTarget.NewTab("a", "/home/me/app"),
            selectPutTarget(
                PutTargetInput(
                    assistant = false,
                    chatMachineId = "a",
                    sessionCwd = "/home/me/app",
                    computers = computers,
                    listings = mapOf("a" to listing(listOf(pane("w9:p1", foreground = "zsh")))),
                    recency = PutInTerminalRecency(order = listOf("a"), pane = mapOf("a" to "pane:w9:p1")),
                    lines = 1,
                ),
            ),
        )

        // Never sends an Agent's command to another computer when its own is unable or offline.
        assertEquals(
            PutTarget.Copy(CopyInsteadReason.UnableOutdated, "a"),
            selectPutTarget(
                PutTargetInput(
                    assistant = false,
                    chatMachineId = "a",
                    sessionCwd = "/home/me/app",
                    computers = computers,
                    listings = mapOf("a" to listing(emptyList(), home = false), "b" to listing(emptyList())),
                    lines = 1,
                ),
            ),
        )
        assertEquals(
            PutTarget.Copy(CopyInsteadReason.Offline, "a"),
            selectPutTarget(
                PutTargetInput(
                    assistant = false,
                    chatMachineId = "a",
                    computers = listOf(PutTargetComputer("a", online = false), PutTargetComputer("b", online = true)),
                    listings = mapOf("a" to listing(emptyList()), "b" to listing(emptyList())),
                    lines = 1,
                ),
            ),
        )

        // Multi-line refused when all sibling home shells are bash; allowed when unknown (Terminal page checks).
        val bashListing = listing(listOf(pane("w9:p1", foreground = "bash")))
        assertEquals(
            PutTarget.Copy(CopyInsteadReason.Lines, "a"),
            selectPutTarget(
                PutTargetInput(
                    assistant = false,
                    chatMachineId = "a",
                    sessionCwd = "/home/me/app",
                    computers = computers,
                    listings = mapOf("a" to bashListing),
                    lines = 2,
                ),
            ),
        )
        assertEquals(
            PutTarget.NewTab("a", "/home/me/app"),
            selectPutTarget(
                PutTargetInput(
                    assistant = false,
                    chatMachineId = "a",
                    sessionCwd = "/home/me/app",
                    computers = computers,
                    listings = mapOf("a" to listing(emptyList())),
                    lines = 3,
                ),
            ),
        )
    }

    @Test
    fun selectPutTargetForAssistantChatReusesIdleShellOrFallsBack() {
        val computers = listOf(PutTargetComputer("a", online = true), PutTargetComputer("b", online = true))
        val idle = mapOf("a" to listing(listOf(pane("w9:p1", foreground = "zsh"), pane("w9:p2", foreground = "bash"))))

        assertEquals(
            PutTarget.ExistingShell("a", "pane:w9:p2"),
            selectPutTarget(
                PutTargetInput(
                    assistant = true,
                    chatMachineId = "hub",
                    computers = computers,
                    listings = idle,
                    recency = PutInTerminalRecency(order = listOf("a"), pane = mapOf("a" to "pane:w9:p2")),
                    lines = 1,
                ),
            ),
        )

        // Busy foreground, running agent, or missing pane opens a new tab instead.
        for (p in listOf(pane("w9:p1", foreground = "vim"), pane("w9:p1", agent = "claude"), pane("w9:p2", foreground = "zsh"))) {
            assertEquals(
                PutTarget.NewTab("a"),
                selectPutTarget(
                    PutTargetInput(
                        assistant = true,
                        chatMachineId = "hub",
                        computers = computers,
                        listings = mapOf("a" to listing(listOf(p))),
                        recency = PutInTerminalRecency(order = listOf("a"), pane = mapOf("a" to "pane:w9:p1")),
                        lines = 1,
                    ),
                ),
            )
        }

        // Skips offline/incapable recent computers; with no recency picks sole capable or Choose.
        assertEquals(
            PutTarget.ExistingShell("b", "pane:w9:p4"),
            selectPutTarget(
                PutTargetInput(
                    assistant = true,
                    chatMachineId = "hub",
                    computers = computers,
                    listings = mapOf(
                        "a" to listing(emptyList(), home = false),
                        "b" to listing(listOf(pane("w9:p4", foreground = "fish"))),
                    ),
                    recency = PutInTerminalRecency(order = listOf("c", "a", "b"), pane = mapOf("b" to "pane:w9:p4")),
                    lines = 1,
                ),
            ),
        )
        assertEquals(
            PutTarget.NewTab("a"),
            selectPutTarget(
                PutTargetInput(
                    assistant = true,
                    chatMachineId = "hub",
                    computers = computers,
                    listings = mapOf("a" to listing(emptyList()), "b" to listing(emptyList(), home = false)),
                    lines = 1,
                ),
            ),
        )
        assertEquals(
            PutTarget.Choose,
            selectPutTarget(
                PutTargetInput(
                    assistant = true,
                    chatMachineId = "hub",
                    computers = computers,
                    listings = mapOf("a" to listing(emptyList()), "b" to listing(emptyList())),
                    lines = 1,
                ),
            ),
        )

        // Multi-line goes into zsh/fish, refused on bash/sh.
        val atA = PutInTerminalRecency(order = listOf("a"), pane = mapOf("a" to "pane:w9:p1"))
        assertEquals(
            PutTarget.ExistingShell("a", "pane:w9:p1"),
            selectPutTarget(PutTargetInput(true, "hub", null, computers, mapOf("a" to listing(listOf(pane("w9:p1", foreground = "zsh")))), atA, lines = 3)),
        )
        assertEquals(
            PutTarget.Copy(CopyInsteadReason.Lines, "a"),
            selectPutTarget(PutTargetInput(true, "hub", null, computers, mapOf("a" to listing(listOf(pane("w9:p1", foreground = "bash")))), atA, lines = 2)),
        )
    }

    @Test
    fun newTabTakesMultilineInspectsHomeSpacePlainShellsOnly() {
        assertNull(newTabTakesMultiline(listing(emptyList())))
        assertNull(newTabTakesMultiline(listing(listOf(pane("w9:p1", foreground = "vim")))))
        assertEquals(false, newTabTakesMultiline(listing(listOf(pane("w9:p1", foreground = "bash")))))
        assertEquals(
            true,
            newTabTakesMultiline(listing(listOf(pane("w9:p1", foreground = "bash"), pane("w9:p2", foreground = "-zsh")))),
        )
        assertNull(
            newTabTakesMultiline(
                listing(
                    listOf(
                        pane("w9:p1", foreground = "bash", sessionId = "s1"),
                        pane("w1:p1", workspaceId = "w1", foreground = "bash"),
                    ),
                ),
            ),
        )
    }

    @Test
    fun recencyDecodeMatchesHomeTerminalFormat() {
        val decoded = PutInTerminalRecency.decode("""{"order":["mac","linux"],"pane":{"mac":"pane:w9:p1","ghost":"pane:x"}}""")
        assertEquals(listOf("mac", "linux"), decoded.order)
        assertEquals(mapOf("mac" to "pane:w9:p1"), decoded.pane)
        assertEquals(PutInTerminalRecency.EMPTY, PutInTerminalRecency.decode("not json"))
    }

    @Test
    fun readsCacheDeduplicatesInFlightAndRespectsFreshWindow() = runTest {
        var now = 10_000L
        val cache = PutInTerminalReadsCache(nowMs = { now })
        val calls = AtomicInteger(0)
        val gate = CompletableDeferred<PanesResponse>()

        val first = async { cache.readListings(listOf("mac")) { calls.incrementAndGet(); gate.await() } }
        val second = async { cache.readListings(listOf("mac")) { calls.incrementAndGet(); gate.await() } }
        gate.complete(listing(listOf(pane("w9:p1", foreground = "zsh"))))
        awaitAll(first, second)
        assertEquals(1, calls.get())
        assertTrue(homeCapableHost(cache.listingOf("mac")) != null)

        // Within 5s window: cached, no new fetch.
        now += 4_000L
        cache.readListings(listOf("mac"), maxAgeMs = PutInTerminalReadsCache.PRESS_FRESH_MS) {
            calls.incrementAndGet()
            listing(emptyList())
        }
        assertEquals(1, calls.get())

        // Past 5s window: refreshes.
        now += 2_000L
        cache.readListings(listOf("mac"), maxAgeMs = PutInTerminalReadsCache.PRESS_FRESH_MS) {
            calls.incrementAndGet()
            listing(listOf(pane("w9:p2", foreground = "fish")))
        }
        assertEquals(2, calls.get())
        assertEquals("pane:w9:p2", homePlainPane(cache.listingOf("mac"), "pane:w9:p2")?.terminal)
    }
}
