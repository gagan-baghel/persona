import { describe, expect, test } from 'claude-code/testing'
import { verdict } from '../hooks/bridge'
import { blockedSlashBuiltins } from '../hooks/slash-commands'

describe('native input slash policy', () => {
  test('admits safe built-ins with arguments and custom skills', () => {
    for (const text of ['/compact', '/clear', '/model sonnet', '/effort high', ' /compact focus on tests ', '/my-skill', '/plugin:review tests', '/Skill_2\targument']) {
      expect(verdict({ id: 'm', text, deadlineMs: 1000 }, 500)).toBe('ok')
    }
  })

  test('refuses unsupported built-ins, including mixed case and arguments', () => {
    for (const name of blockedSlashBuiltins.split(' ')) {
      for (const text of [`/${name}`, ` /${name.toUpperCase()} arg`]) {
        expect(verdict({ id: 'm', text, deadlineMs: 1000 }, 500)).toBe('command')
      }
    }
  })

  test('refuses built-in aliases', () => {
    for (const text of ['/RC', '/allowed-tools Bash', '/marketplace list']) {
      expect(verdict({ id: 'm', text, deadlineMs: 1000 }, 500)).toBe('command')
    }
  })

  test('refuses malformed names and multiple command lines', () => {
    for (const text of ['/', '//compact', '/tmp/file', '/skill.name', '/2skill', '/skill!', '/compact\n/exit', '/model\rsonnet', '/skill\0arg']) {
      expect(verdict({ id: 'm', text, deadlineMs: 1000 }, 500)).toBe('command')
    }
    expect(verdict({ id: 'm', text: '/compact', deadlineMs: 1000 }, 1001)).toBe('late')
    expect(verdict({ id: 'm', text: '/compact ' + 'x'.repeat(200_000), deadlineMs: 1000 }, 500)).toBe('invalid')
  })
})
