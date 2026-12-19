import { existsSync, readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';

// Run the sidebar handlers, projections and journal on the host. Only native APIs and ArkUI builders are replaced.
export function registerSidebarGroupHost() {
  const nativeImports = ['@kit.ArkUI', '@kit.ArkTS', '../platform/HubTransport', '../platform/LocalStore',
    '../design/Colors', '../design/Symbols', '../design/Tokens', '../design/Strings',
    '../models/ClientModel', '../models/ToastCenter', '../platform/Haptics', './DeviceLook', './DirectionBranch'];
  return registerHooks({
    resolve(spec, context, next) {
      if (nativeImports.includes(spec) || (context.parentURL?.endsWith('/SidebarLayoutSettings.ets') &&
        ['../design/Controls', '../design/NormalizedPrimitives', '../platform/NativeEnvironment', './LayoutMoveButtons'].includes(spec))) {
        return { url: 'wave44a:native', shortCircuit: true };
      }
      if (spec.startsWith('.') && context.parentURL?.includes('/main/ets/')) {
        for (const ext of ['.ets', '.ts']) {
          const url = new URL(spec + ext, context.parentURL);
          if (existsSync(url)) return { url: url.href, shortCircuit: true };
        }
      }
      return next(spec, context);
    },
    load(url, context, next) {
      if (url === 'wave44a:native') return { format: 'module', shortCircuit: true, source: `
        export const toasts = [], deviceLook = { sidebarConversationTreeEnabled: false };
        export const DirectionBranchContents = {}, DirectionBranchControl = {}, DirectionBranchStatus = {};
        export const util = { generateRandomUUID() { throw Error('group write did not supply its own operation ID'); } };
        export class HttpFailure extends Error { constructor(status, code, resultUnknown, resultPending) {
          super(code); Object.assign(this, { status, code, resultUnknown, resultPending });
        } }
        export class HubTransport {} export class EndpointConfig {} export class LocalStore {}
        export const toastCenter = Object.fromEntries(['success', 'info', 'error'].map(kind => [kind, (...args) => toasts.push([kind, ...args])]));
        export const Haptics = { tap() {}, selection() {}, error() {} }, tr = key => key, trError = tr;
        export const Colors = {}, Symbols = {}, Tokens = {}, ClientModel = {}, SymbolGlyphModifier = {},
          ButtonStyles = {}, PersonaSectionLabel = {}, nativeEnvironment = {}, LayoutMoveButtons = {},
          CapsuleSegmentButtonV2 = {}, LengthMetrics = {}, SegmentButtonV2Items = {};
      ` };
      if (!url.endsWith('.ets')) return next(url, context);
      let code = readFileSync(new URL(url), 'utf8');
      if (/\/(SidebarConversationGroups|SidebarDirectionEntry|SidebarLayoutSettings|ConversationGroupEditorSheet|PhoneRecentChatMenu)\.ets$/.test(url)) {
        // Each builder/build block closes at its declaration indentation; keep all non-UI methods intact.
        code = code.replace(/^  (?:@Builder [^\n]*|build\(\) \{)\n[\s\S]*?^  \}/gm, '')
          .replace(/@ComponentV2\s+/g, '').replace(/\bstruct /g, 'class ').replace(/@Monitor\([^)]*\)\s*/g, '');
      }
      if (url.endsWith('/SidebarConversationGroups.ets')) code += '\nexport { ConversationGroupHeadingMenu, ConversationGroupRowMenu };';
      code = code.replace(/@(ObservedV2|Trace|Computed|Require|Param|Once|Local|Event|BuilderParam)\s+/g, '');
      return { format: 'module', source: stripTypeScriptTypes(code), shortCircuit: true };
    }
  });
}
