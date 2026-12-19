import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, symlinkSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import {
  isInboxKnowledgeReadAllowed,
} from '../lib/inbox-policy.js'

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'agy-kb-read-'))
  t.after(() => rmSync(root, { recursive: true, force: true }))
  const home = join(root, 'home')
  const personaDir = join(home, '.persona')
  const assistantDir = join(personaDir, 'assistant')
  const dataDir = join(personaDir, 'data')
  const personaSkills = join(personaDir, 'skills')
  const claudeSkills = join(home, '.claude', 'skills')
  for (const d of [assistantDir, dataDir, personaSkills, claudeSkills]) mkdirSync(d, { recursive: true })
  const kbFile = join(dataDir, 'chats', 'c1.json')
  mkdirSync(join(dataDir, 'chats'), { recursive: true })
  writeFileSync(kbFile, '{}')
  const skillFile = join(personaSkills, 'my-skill', 'SKILL.md')
  mkdirSync(join(personaSkills, 'my-skill'), { recursive: true })
  writeFileSync(skillFile, '# skill')
  const claudeSkillFile = join(claudeSkills, 'claude-skill', 'SKILL.md')
  mkdirSync(join(claudeSkills, 'claude-skill'), { recursive: true })
  writeFileSync(claudeSkillFile, '# claude skill')
  // Bounded one-level skill symlink, matching inboxReadRules().
  const linkTarget = join(root, 'linked-skill-target')
  mkdirSync(linkTarget, { recursive: true })
  const linkedFile = join(linkTarget, 'SKILL.md')
  writeFileSync(linkedFile, '# linked')
  symlinkSync(linkTarget, join(personaSkills, 'linked-skill'))
  const linkedViaSymlink = join(personaSkills, 'linked-skill', 'SKILL.md')
  // Outside roots.
  const outside = join(root, 'outside', 'secret.txt')
  mkdirSync(join(root, 'outside'), { recursive: true })
  writeFileSync(outside, 'secret')
  const secretInData = join(dataDir, 'secret.key')
  writeFileSync(secretInData, 'key')
  return { root, home, personaDir, assistantDir, dataDir, personaSkills, claudeSkills, kbFile, skillFile, claudeSkillFile, linkedViaSymlink, outside, secretInData }
}

function call(toolName, toolInput, rawToolCall) {
  return { toolName, toolInput, rawToolCall }
}

// agy's real permission payloads carry the resolved path in locations/title/rawInput; the scoped
// reader requires rawToolCall path fields in strict mode.
function readCall(path, { tool = 'Read', rawName = 'read_file', resolved = path } = {}) {
  return call(tool, { file_path: path }, {
    name: rawName, kind: 'read', title: `File ${resolved}`,
    locations: [{ path: resolved }], rawInput: { Path: path },
  })
}

test('isInboxKnowledgeReadAllowed: allows read-only tools inside persona data and skill roots', (t) => {
  const f = fixture(t)
  const scope = { personaDir: f.personaDir, home: f.home }
  const cases = [
    ['Read kb file', readCall(f.kbFile)],
    ['read_file persona skill', readCall(f.skillFile, { rawName: 'read_file' })],
    ['view_file claude skill', readCall(f.claudeSkillFile, { tool: 'view_file', rawName: 'view_file' })],
    ['Read bounded skill symlink path', readCall(f.linkedViaSymlink)],
    ['Grep inside data with content pattern', call('Grep', { pattern: 'token', path: f.dataDir }, { name: 'grep_search', kind: 'search', rawInput: { Query: 'token', SearchPath: f.dataDir } })],
    ['grep_search skill dir', call('grep_search', { pattern: 'x', path: f.personaSkills }, { name: 'grep_search', kind: 'search', rawInput: { Query: 'x', SearchPath: f.personaSkills } })],
  ]
  for (const [label, c] of cases) {
    assert.equal(isInboxKnowledgeReadAllowed({ ...c, baseCwd: f.personaDir, home: f.home, knowledge: scope }), true, label)
  }
})

test('isInboxKnowledgeReadAllowed: fails closed outside roots, escapes, writes and non-read tools', (t) => {
  const f = fixture(t)
  const scope = { personaDir: f.personaDir, home: f.home }
  const bad = [
    ['outside file', call('Read', { file_path: f.outside }, { name: 'Read', kind: 'read' })],
    ['dotdot escape', call('Read', { file_path: join(f.dataDir, '..', '..', 'outside', 'secret.txt') }, { name: 'Read', kind: 'read' })],
    ['write tool', call('Write', { file_path: f.kbFile, content: 'x' }, { name: 'Write', kind: 'write' })],
    ['bash command', call('Bash', { command: 'cat ' + f.kbFile }, { name: 'Bash', kind: 'execute' })],
    ['grep with path outside', call('Grep', { pattern: 'x', path: f.outside }, { name: 'grep_search', kind: 'search' })],
    ['missing paths', call('Read', {}, { name: 'Read', kind: 'read' })],
    ['non-inbox scope absent', { ...call('Read', { file_path: f.kbFile }, { name: 'Read', kind: 'read' }), knowledge: null }],
  ]
  for (const [label, c] of bad) {
    assert.equal(isInboxKnowledgeReadAllowed({ ...c, baseCwd: f.personaDir, home: f.home, knowledge: scope }), false, label)
  }
})

test('isInboxKnowledgeReadAllowed: allows filename-filtered grep and cwd-relative Read ../ titles from assistant dir', (t) => {
  const f = fixture(t)
  const scope = { personaDir: f.personaDir, home: f.home }
  const good = [
    [
      'grep_search inside data with filename Includes filter',
      call('grep_search', { pattern: 'token', path: f.dataDir, include: '*.json' }, {
        name: 'grep_search', kind: 'search',
        rawInput: { Query: 'token', SearchPath: f.dataDir, Includes: ['*.json'] },
      }),
    ],
    [
      'Grep inside persona skills with filename glob filter',
      call('Grep', { pattern: 'skill', path: f.personaSkills, glob: '*.md' }, {
        name: 'grep_search', kind: 'search',
        rawInput: { Query: 'skill', SearchPath: f.personaSkills, Includes: ['*.md'] },
      }),
    ],
    [
      'agy 1.5.26 nameless Read ../data title from assistant baseCwd',
      call('Read', { file_path: f.kbFile }, {
        kind: 'read', title: 'Read ../data/chats/c1.json',
        locations: [{ path: f.kbFile }], rawInput: { Path: f.kbFile },
      }),
    ],
    [
      'view_file Read ../skills title from assistant baseCwd',
      call('view_file', { file_path: f.skillFile }, {
        name: 'view_file', kind: 'read', title: 'Read ../skills/my-skill/SKILL.md',
        locations: [{ path: f.skillFile }], rawInput: { AbsolutePath: f.skillFile },
      }),
    ],
    [
      'Read ../skills/linked-skill title through bounded one-level skill symlink',
      call('Read', { file_path: f.linkedViaSymlink }, {
        kind: 'read', title: 'Read ../skills/linked-skill/SKILL.md',
        locations: [{ path: f.linkedViaSymlink }], rawInput: { Path: f.linkedViaSymlink },
      }),
    ],
  ]
  for (const [label, c] of good) {
    assert.equal(isInboxKnowledgeReadAllowed({ ...c, baseCwd: f.assistantDir, home: f.home, knowledge: scope }), true, label)
  }

  const bad = [
    [
      'grep_search with traversal Includes filter',
      call('grep_search', { pattern: 'secret', path: f.dataDir }, {
        name: 'grep_search', kind: 'search',
        rawInput: { Query: 'secret', SearchPath: f.dataDir, Includes: ['../outside/*'] },
      }),
    ],
    [
      'Grep with absolute glob filter',
      call('Grep', { pattern: 'secret', path: f.dataDir, glob: '/etc/*' }, {
        name: 'grep_search', kind: 'search',
        rawInput: { Query: 'secret', SearchPath: f.dataDir },
      }),
    ],
    [
      'Grep with path-bearing include filter',
      call('Grep', { pattern: 'secret', path: f.dataDir, include: 'sub/*.json' }, {
        name: 'grep_search', kind: 'search',
        rawInput: { Query: 'secret', SearchPath: f.dataDir },
      }),
    ],
    [
      'Read with escaping relative ../ title from assistant baseCwd',
      call('Read', { file_path: f.kbFile }, {
        kind: 'read', title: 'Read ../../outside/secret.txt',
        locations: [{ path: f.kbFile }], rawInput: { Path: f.kbFile },
      }),
    ],
    [
      'Read with escaping absolute title',
      call('Read', { file_path: f.kbFile }, {
        kind: 'read', title: `Read ${f.outside}`,
        locations: [{ path: f.kbFile }], rawInput: { Path: f.kbFile },
      }),
    ],
  ]
  for (const [label, c] of bad) {
    assert.equal(isInboxKnowledgeReadAllowed({ ...c, baseCwd: f.assistantDir, home: f.home, knowledge: scope }), false, label)
  }
})
