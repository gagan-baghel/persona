package persona.core.contracts

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.ExtensionDependent
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionPackMember
import persona.core.contracts.api.supportsExtensionSecretReferences
import persona.core.contracts.generated.ExtensionScheduleRuleKind
import persona.core.contracts.generated.ExtensionScheduleRunStatus
import persona.core.contracts.generated.ExtensionScheduleState

class ExtensionDetailTest {
    @Test fun integerStepDecodesFromTheFormAndIsOptional() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"example",
            "form":{"fields":[
                {"name":"goal","type":"integer","step":250},
                {"name":"count","type":"integer"},
                {"name":"large","type":"integer","step":9007199254740991}
            ]}
        }"""))
        assertEquals(250L, detail.form[0].step)
        assertNull(detail.form[1].step)
        assertEquals(9007199254740991L, detail.form[2].step)
    }

    @Test fun installedDetailsRetainDependencyStatesAndPackConstraints() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"example-pack",
            "depends":[
                {"id":"base","name":"Base","version":">=2.0.0","state":"old","installed":"1.0.0"},
                {"id":"missing","state":"missing"},
                {"id":"waiting","state":"not_ready"},
                {"id":"disabled","state":"disabled"},
                {"id":"ready","state":"ok"},
                {"id":"future","state":"future-state"}
            ],
            "extension_pack":[{"id":"member","market":"example","version":"^1.0.0"},{"id":"other"}]
        }"""))
        assertEquals(listOf("old", "missing", "not_ready", "disabled", "ok", "future-state"), detail.depends.map { it.state })
        assertEquals("Base", detail.depends.first().name)
        assertEquals(">=2.0.0", detail.depends.first().version)
        assertEquals("1.0.0", detail.depends.first().installed)
        assertEquals(listOf(ExtensionPackMember("member", "example", "^1.0.0"), ExtensionPackMember("other")), detail.extensionPack)
    }

    @Test fun packSwitchFieldsDecodeFromANewHub() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"example-pack",
            "pack_members_follow":true,
            "pack_on":[{"id":"base","name":"Base"},{"id":"addon"}],
            "pack_off":["base","addon"]
        }"""))
        assertTrue(detail.packMembersFollow)
        assertEquals(listOf(ExtensionDependent("base", "Base"), ExtensionDependent("addon")), detail.packOn)
        assertEquals("addon", detail.packOn.last().label)
        assertEquals(listOf("base", "addon"), detail.packOff)
    }

    @Test fun olderHubsHaveNoDependencyOrMemberSections() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{"id":"example"}"""))
        assertTrue(detail.depends.isEmpty())
        assertTrue(detail.extensionPack.isEmpty())
        assertFalse(detail.packMembersFollow)
        assertTrue(detail.packOn.isEmpty())
        assertTrue(detail.packOff.isEmpty())
    }

    @Test fun secretReferencesUsersAndRulesDecodeAndOldHubsDefaultToEmpty() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"example-vault",
            "secrets":[{"name":"token","set":true,"reference":{"provider":"example-vault","provider_name":"Example Vault","reference":"op://Dev/Notes/token","title":"Notes token"}}],
            "secret_users":[
                {"kind":"extension","extension":"example-notes","extension_name":"Notes","secret":"api_key","secret_title":"API Key","reference":"op://Dev/Notes/token"},
                {"kind":"launcher","launcher":"work","launcher_name":"Work Gateway","machine":"m-1","reference":"op://Dev/Notes/token"}
            ],
            "handoff_rules":[{"id":"0123456789abcdef","reference":"op://Dev/Notes/token","launcher":"work","machine":"m-1","by":"owner","at":"2026-11-20T08:00:00Z"}],
            "unknown_future_field":{"value":"not read"}
        }"""))
        val reference = detail.secrets.single().reference!!
        assertEquals("Example Vault", reference.providerLabel)
        assertEquals("op://Dev/Notes/token", reference.reference)
        assertEquals("Notes token", reference.title)
        assertEquals(listOf("extension", "launcher"), detail.secretUsers.map { it.kind })
        assertEquals("Work Gateway", detail.secretUsers[1].launcherName)
        assertEquals("m-1", detail.secretUsers[1].machine)
        assertEquals("0123456789abcdef", detail.handoffRules.single().id)
        assertEquals("owner", detail.handoffRules.single().by)

        val old = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{"id":"old","secrets":[{"name":"token","set":true}]}"""))
        assertNull(old.secrets.single().reference)
        assertTrue(old.secretUsers.isEmpty())
        assertTrue(old.handoffRules.isEmpty())
    }

    @Test fun canonicalAndCompatibilitySecretReferenceFeaturesAreRecognized() {
        assertTrue(supportsExtensionSecretReferences(setOf("extension_secret_references")))
        assertTrue(supportsExtensionSecretReferences(setOf("plugin_secret_references")))
        assertFalse(supportsExtensionSecretReferences(setOf("launcher_secret_references")))
        assertFalse(supportsExtensionSecretReferences(emptySet()))
    }

    @Test fun entryListSchemaDynamicSecretsAndUserEntryTitlesDecode() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"example-entries",
            "form":{"fields":[
                {
                    "name":"accounts",
                    "type":"array",
                    "title":"Accounts",
                    "required":true,
                    "min_items":0,
                    "max_items":4,
                    "secret":{"name":"account_key","title":"Account key","description":"API token","required":true,"hint":"last4"},
                    "items":{
                        "type":"object",
                        "fields":[
                            {"name":"name","type":"string","title":"Name","required":true},
                            {"name":"address","type":"string","title":"Address","format":"uri","required":true,"clears_secret":true}
                        ]
                    }
                }
            ]},
            "config":{"accounts":[{"_id":"entry_saved","name":"One","address":"https://one.example.com"}]},
            "secrets":[
                {"name":"fixed_key","title":"Fixed key","set":true,"hint":"9999"},
                {"name":"entry_saved","title":"Account key","required":true,"set":true,"hint":"1234","list":"accounts","entry_title":"One"}
            ],
            "secret_users":[
                {"kind":"extension","extension":"example-entries","extension_name":"Example Entries","secret":"entry_saved","secret_title":"Account key","entry_title":"One","reference":"op://Dev/Accounts/one"}
            ]
        }"""))
        val listField = detail.form.single()
        assertTrue(listField.isEntryList)
        assertEquals(4, listField.maxItems)
        assertEquals(0, listField.minItems)
        assertEquals("account_key", listField.secret!!.name)
        assertEquals("Account key", listField.secret!!.title)
        assertEquals("last4", listField.secret!!.hint)
        assertEquals(listOf("name", "address"), listField.items!!.fields!!.map { it.name })
        assertEquals(true, listField.items!!.fields!![1].clearsSecret)

        assertFalse(detail.secrets[0].isEntrySecret)
        assertEquals("9999", detail.secrets[0].hint)
        assertTrue(detail.secrets[1].isEntrySecret)
        assertEquals("accounts", detail.secrets[1].list)
        assertEquals("One", detail.secrets[1].entryTitle)
        assertEquals("1234", detail.secrets[1].hint)
        assertEquals("One", detail.secretUsers.single().entryTitle)
    }

    @Test fun schedulesDecodeIncludingNextTextAndOmitToNullOnOlderHubs() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"health-reminders",
            "schedules":[
                {
                    "id":"water",
                    "title":"Water reminders",
                    "rule":{"kind":"interval","every_minutes":30},
                    "rule_text":"Every 30 minutes",
                    "state":"on",
                    "next_run":"2026-12-07T07:00:00Z",
                    "next_text":"Next: Mon, Dec 7, 15:00 GMT+8",
                    "last_run":{"run":"20261207T063000Z-a1b2c3","due":"2026-12-07T06:30:00Z","status":"ok","status_text":"Done","attempt":1}
                }
            ]
        }"""))
        val schedule = detail.schedules!!.single()
        assertEquals("water", schedule.id.raw)
        assertEquals("Water reminders", schedule.title)
        assertEquals(ExtensionScheduleRuleKind.Interval, schedule.rule.kind)
        assertEquals(30, schedule.rule.everyMinutes)
        assertEquals("Every 30 minutes", schedule.ruleText)
        assertEquals(ExtensionScheduleState.On, schedule.state)
        assertEquals("2026-12-07T07:00:00Z", schedule.nextRun)
        assertEquals("Next: Mon, Dec 7, 15:00 GMT+8", schedule.nextText)
        assertEquals(ExtensionScheduleRunStatus.Ok, schedule.lastRun?.status)
        assertEquals("Done", schedule.lastRun?.statusText)

        val older = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{"id":"legacy"}"""))
        assertNull(older.schedules)
    }

    @Test fun plainObjectListsAndLinkedModelEffortFieldsDecode() {
        val detail = ExtensionDetail.decode(JsonCodec.parseToJsonElement("""{
            "id":"example-router",
            "form":{"fields":[
                {"name":"launcher","type":"string","format":"launcher"},
                {"name":"machine","type":"string","format":"machine"},
                {"name":"model","type":"string","format":"model","launcher_field":"launcher","machine_field":"machine"},
                {"name":"effort","type":"string","format":"effort","model_field":"model"},
                {
                    "name":"aliases",
                    "type":"array",
                    "title":"Command aliases",
                    "unique_items":true,
                    "max_items":32,
                    "default":[{"prefix":"/alpha","launcher":"synth-fixed","model":"synth-alpha","effort":"high"}],
                    "items":{
                        "type":"object",
                        "fields":[
                            {"name":"prefix","type":"string","required":true},
                            {"name":"launcher","type":"string","format":"launcher"},
                            {"name":"model","type":"string","format":"model","launcher_field":"launcher","machine_field":"machine"},
                            {"name":"effort","type":"string","format":"effort","model_field":"model"},
                            {"name":"machine","type":"string","format":"machine"}
                        ]
                    }
                }
            ]}
        }"""))
        assertEquals("launcher", detail.form[2].launcherField)
        assertEquals("machine", detail.form[2].machineField)
        assertTrue(detail.form[2].picksModel)
        assertEquals("model", detail.form[3].modelField)
        assertTrue(detail.form[3].picksEffort)

        val aliases = detail.form[4]
        assertTrue(aliases.isObjectList)
        assertFalse(aliases.isEntryList)
        assertTrue(aliases.hasNonEmptyDefaultList)
        assertEquals(true, aliases.uniqueItems)
        val itemFields = aliases.items!!.fields!!
        assertEquals("launcher", itemFields[2].launcherField)
        assertEquals("machine", itemFields[2].machineField)
        assertTrue(itemFields[2].picksModel)
        assertEquals("model", itemFields[3].modelField)
        assertTrue(itemFields[3].picksEffort)

        val fixedLauncher = JsonCodec.decodeFromString<persona.core.contracts.api.LauncherModels>(
            """{"agent":"claude","model_policy":"fixed","models":[{"id":"synth-alpha","name":"Synth Alpha"}]}""",
        )
        assertEquals("fixed", fixedLauncher.modelPolicy)
        val passthroughProvider = JsonCodec.decodeFromString<persona.core.contracts.api.ProviderModels>(
            """{"agent":"codex","machine":"desk","model_policy":"passthrough","models":[{"id":"gpt-5","name":"GPT-5"}]}""",
        )
        assertEquals("passthrough", passthroughProvider.modelPolicy)
        assertEquals("passthrough", passthroughProvider.toLauncherModels().modelPolicy)
        val legacyLauncher = JsonCodec.decodeFromString<persona.core.contracts.api.LauncherModels>(
            """{"agent":"claude","models":[]}""",
        )
        assertNull(legacyLauncher.modelPolicy)
    }
}
