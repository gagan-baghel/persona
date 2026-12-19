import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { stripTypeScriptTypes } from 'node:module';

function component(name) {
  return readFileSync(new URL('../entry/src/main/ets/components/' + name + '.ets', import.meta.url), 'utf8');
}

function member(source, opening) {
  const start = source.indexOf(opening);
  assert.ok(start >= 0, opening);
  return source.slice(start, source.indexOf('\n  }', start) + 4);
}

test('both sidebar editors and the model sheet expose localized actions, selection and real native samples', () => {
  const settings = component('ConversationLayoutSettings'), sidebar = component('SidebarLayoutSettings');
  const arrows = component('LayoutMoveButtons');
  for (const entry of [settings, component('NavigationOrderSheet')]) assert.match(entry, /SidebarLayoutSettings\(\{/);
  assert.match(sidebar, /this\.pageList\(this\.rows\.omitted, true\)/);
  assert.match(sidebar, /key === 'settings'[\s\S]+else if \(this\.model\.supportsSidebarVisibility\(\)/);
  assert.match(sidebar, /accessibilityText\(tr\(omitted \? 'navigation_restore_named' : 'navigation_hide_named'\)/);
  assert.match(arrows, /accessibilityText\(tr\(up \? 'navigation_move_up' : 'navigation_move_down'\)/);
  assert.match(settings, /accessibilitySelected\(\(this\.pendingStyle \?\? this\.modelStyle\?\.variant\) === variant\)/);
  assert.match(settings, /ComposerModelLabel\(\{ compact: variant === 'compact'/);
  assert.match(component('SessionComposerModeChip'), /ComposerModelLabel\(\{ compact: this\.compact/);
  const keys = new Set([...`${settings}\n${sidebar}\n${arrows}`.matchAll(/'((?:conversation_layout|navigation)_[a-z_]+)'/g)]
    .map(match => match[1]));
  for (const locale of ['base', 'en_US', 'zh_CN', 'ja_JP']) {
    const root = new URL(`../entry/src/main/resources/${locale}/element/`, import.meta.url);
    const entries = readdirSync(root).filter(name => name.endsWith('.json')).flatMap(name =>
      JSON.parse(readFileSync(new URL(name, root), 'utf8')).string ?? []);
    for (const key of keys) {
      const values = entries.filter(entry => entry.name === key);
      assert.equal(values.length, 1, `${locale} ${key}`);
      assert.ok(values[0].value.trim().length, `${locale} ${key}`);
      if (/^navigation_(move_(up|down)|(restore|hide)_named)$/.test(key)) {
        assert.equal(values[0].value.match(/\{name\}/g)?.length, 1, `${locale} ${key}`);
      }
    }
  }
});

test('a retained message footer refreshes the affected row when live content changes', () => {
  const source = component('ConversationMessageFooter');
  assert.match(source, /ForEach\(this\.footerRows,/);
  assert.match(source, /\(row: FooterActionRow\) => row\.key/);
  const renderedRows = member(source, 'get footerRows()');
  const key = member(source, 'private actionKey(');
  const Footer = new Function('translationActionLabel',
    stripTypeScriptTypes('class Footer {\n' + renderedRows + '\n' + key + '\n}') + '\nreturn Footer;')(
    translation => translation.running ? 'Stop' : 'Translate');
  const ids = ['core/message.translate', 'translation-mode', 'translation-read', 'core/message.turn-usage', 'core/message.copy'];
  const footer = Object.assign(new Footer(), {
    actions: ids.map(id => ({ id, label: '', enabled: true })),
    translation: { running: false, visible: true, inPlace: false },
    readingTranslation: false,
    usageLabel: '1,200 tokens',
  });
  const rowKeys = () => footer.footerRows.map(row => row.key);
  const change = (id, update) => {
    const before = rowKeys();
    update();
    const after = rowKeys();
    assert.deepEqual(after.filter((key, index) => key !== before[index]), [after[ids.indexOf(id)]]);
    assert.deepEqual(footer.footerRows.map(row => row.action.id), ids);
  };

  change('core/message.turn-usage', () => { footer.usageLabel = '1,200 tokens · $0.02'; });
  change('translation-mode', () => { footer.translation.inPlace = true; });
  change('translation-read', () => { footer.readingTranslation = true; });
  change('core/message.translate', () => { footer.translation.visible = false; });
  change('core/message.translate', () => { footer.translation.running = true; });
  change('core/message.copy', () => { footer.actions[4] = { ...footer.actions[4], enabled: false }; });
});

test('the compact picker shortens the label but still announces the current model, effort and pending state', () => {
  const chip = component('SessionComposerModeChip');
  const methods = ['level', 'modelLabel', 'description'].map(name => member(chip, 'private ' + name + '('));
  const Picker = new Function('tr', stripTypeScriptTypes('class Picker {\n' + methods.join('\n') + '\n}') + '\nreturn Picker;')(
    key => key === 'model' ? 'Model' : key);
  const picker = Object.assign(new Picker(), { modes: {
    modelName: () => 'Sample model', currentEffort: () => 'high', pendingEffort: () => 'medium',
    pendingSwitch: () => undefined, usesAssistantPicker: () => false, usesLauncherDefault: () => false,
  } });
  const label = component('ComposerModelLabel');
  const fields = ['pickerLabel', 'effortLabel'].map(name => member(label, 'private ' + name + '('));
  const Label = new Function('tr', stripTypeScriptTypes('class Label {\n' + fields.join('\n') + '\n}') + '\nreturn Label;')(
    key => key === 'model' ? 'Model' : key);
  const display = () => {
    const sample = Object.assign(new Label(), { compact: picker.compact, name: picker.modelLabel(), effort: picker.level(picker.modes.currentEffort()) });
    return [sample.pickerLabel(), sample.effortLabel()];
  };
  assert.deepEqual(display(), ['Sample model', 'high']);
  assert.equal(picker.description(), 'Sample model high pending medium');
  picker.compact = true;
  assert.deepEqual(display(), ['Model', '']);
  assert.equal(picker.description(), 'Model Sample model high pending medium');
  picker.compact = false;
  picker.modes.modelName = () => '';
  assert.equal(display()[0], '');
  picker.modes.usesAssistantPicker = () => true;
  assert.equal(display()[0], 'rm_default_row');
});

test('native style samples preview immediately, reconcile failed saves and reject stale or unoffered choices', async () => {
  const source = component('ConversationLayoutSettings');
  const methods = ['private editorKey(', 'private canEditStyle(', 'private async editModelStyle('].map(name => member(source, name));
  const Editor = new Function('placementEditorWritable', stripTypeScriptTypes('class Editor {\n' + methods.join('\n') + '\n}') +
    '\nreturn Editor;')(status => status === 'ready' || status === 'conflict');
  const calls = [];
  let finish;
  const editor = Object.assign(new Editor(), { active: true, formFactor: 'regular', styleOpen: true,
    modelStyle: { variant: 'full', choices: ['full', 'compact'] },
    model: { scope: () => 'example', connectionGeneration: () => 1, viewerRole: 'full', connected: true,
      publicPlacementEditorStatus: 'ready', editComposerModelVariant: (form, choice) => {
        calls.push([form, choice]);
        return new Promise(resolve => { finish = resolve; });
      } }
  });
  editor.styleOwner = editor.editorKey();
  await editor.editModelStyle('restore');
  await editor.editModelStyle('full');
  const pending = editor.editModelStyle('compact');
  assert.equal(editor.pendingStyle, 'compact');
  editor.model.publicPlacementEditorStatus = 'conflict';
  finish();
  await pending;
  assert.equal(editor.pendingStyle, undefined);
  assert.equal(editor.modelStyle.variant, 'full');
  editor.formFactor = 'compact';
  await editor.editModelStyle('compact');
  assert.deepEqual(calls, [['regular', 'compact']]);
});

test('live composer availability adds and removes only the corresponding pinned tool', () => {
  const source = component('ConversationComposerTools');
  assert.match(source, /ForEach\(this\.visibleTools,/);
  const visibleTools = member(source, 'get visibleTools()');
  const Tools = new Function(stripTypeScriptTypes('class Tools {\n' + visibleTools + '\n}') + '\nreturn Tools;')();
  const [expand, attach, model, dictation, reference] = [
    'core/composer.expand', 'core/composer.open-attachments', 'core/composer.model', 'module/voice/dictation',
    'core/composer.reference-file',
  ];
  const tools = Object.assign(new Tools(), {
    ordered: [expand, attach, model, dictation, reference],
    expandAvailable: false,
    modelAvailable: true,
    dictationAvailable: true,
    showExtraTools: true,
  });
  assert.deepEqual(tools.visibleTools, [attach, model, dictation, reference]);
  tools.dictationAvailable = false;
  assert.deepEqual(tools.visibleTools, [attach, model, reference]);
  tools.expandAvailable = true;
  tools.modelAvailable = false;
  assert.deepEqual(tools.visibleTools, [expand, attach, reference]);
  tools.showExtraTools = false;
  tools.dictationAvailable = true;
  assert.deepEqual(tools.visibleTools, [expand, attach, dictation]);
});
