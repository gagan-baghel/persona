// Personal agents' Gemini providers and attachment blocks on HarmonyOS (#31778): the same names, marks and rules as
// the web's (web/src/lib/agents.test.ts "attachment blocks") and Apple's (PersonalAgentAttachmentTests.swift).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';

const source = readFileSync(new URL('../entry/src/main/ets/core/PersonalAgents.ts', import.meta.url), 'utf8');
const core = await import('data:text/javascript;base64,' + Buffer.from(stripTypeScriptTypes(source)).toString('base64'));

test('Gemini providers are named and marked, others keep their letters', () => {
  assert.equal(core.personalAgentProviderLabel('gemini_app'), 'Gemini for Mac');
  assert.equal(core.personalAgentProviderLabel('gemini_tasks'), 'Gemini');
  assert.equal(core.personalAgentProviderLabel(''), 'Other');
  assert.deepEqual(['gemini_app', 'gemini_tasks', 'claude_duet'].map(core.personalAgentProviderMark), ['gemini', 'gemini', 'claude']);
  for (const other of ['grok_bot', 'dots', 'muse', 'cue', 'some_new_bot', '']) assert.equal(core.personalAgentProviderMark(other), '');
});

test('attachment blocks become attachments, never text with a local path or JSON', () => {
  const [m] = core.parsePersonalAgentMessages({ messages: [{ externalId: 'm1', role: 'assistant', createTimeMs: 1, blocks: [
    { type: 'text', text: 'Here you go' },
    { type: 'attachment', kind: 'image', name: 'Generated image 1', url: 'https://example.com/i/1.png' },
    { type: 'attachment', kind: 'image/png', name: '/Users/someone/Pictures/gemini/out-2.png' },
    { type: 'attachment', kind: 'image', name: 'evil.png', url: 'javascript:alert(1)' },
    { type: 'attachment', kind: 'file', name: 'C:\\Users\\someone\\report.pdf' }
  ] }] });
  assert.equal(m.plainText, 'Here you go');
  assert.deepEqual(m.attachments, [
    { name: 'Generated image 1', image: true, url: 'https://example.com/i/1.png' },
    { name: 'out-2.png', image: true, url: '' },
    { name: 'evil.png', image: true, url: '' },
    { name: 'report.pdf', image: false, url: '' }
  ]);
  const [plain] = core.parsePersonalAgentMessages({ messages: [{ externalId: 'm2', role: 'user', blocks: [{ type: 'text', text: 'hi' }] }] });
  assert.deepEqual(plain.attachments, []);
});

test('only an https address with a plain host is ever used', () => {
  for (const bad of ['javascript:alert(1)', 'JAVASCRIPT:alert(1)', 'data:image/png;base64,AAAA', 'file:///etc/passwd', 'http://example.com/a.png',
    '//example.com/a.png', '/api/v1/x', 'https://user:pw@example.com/a.png', 'https://example.com@evil.test/a.png', 'https://', '',
    'https://example.com/a b.png', 'https://example.com/a\n.png']) {
    assert.equal(core.safePersonalAgentAttachmentUrl(bad), '', bad);
  }
  assert.equal(core.safePersonalAgentAttachmentUrl(' HTTPS://example.com:8443/x.png?s=0 '), 'https://example.com:8443/x.png?s=0');
});

test('kinds and names are read defensively', () => {
  assert.ok(['image', 'IMAGE', ' image/jpeg ', 'image/webp'].every(core.isPersonalAgentImageKind));
  assert.ok(!['', 'imagery', 'application/pdf', 'file'].some(core.isPersonalAgentImageKind));
  assert.equal(core.personalAgentAttachmentName('a\u0000b\nc.png', ''), 'abc.png');
  assert.equal(core.personalAgentAttachmentName('x'.repeat(300), '').length, 200);
  assert.equal(core.personalAgentAttachmentName('', 'https://example.com/p/%E5%9B%BE.png?x=1'), '图.png');
  assert.equal(core.personalAgentAttachmentName('', 'https://example.com/p/%E0%A4%A.png'), '%E0%A4%A.png');
});
