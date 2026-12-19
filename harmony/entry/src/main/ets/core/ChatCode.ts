// Small native text runs for common chat fences. Copy always uses the original fence body.
export type CodeInk = 'plain' | 'keyword' | 'string' | 'literal' | 'comment' | 'added' | 'removed';
export interface CodeRun { offset: number; ink: CodeInk; text: string; }

const languageNames = new Map<string, string>([
  ['ts', 'TypeScript'], ['typescript', 'TypeScript'], ['tsx', 'TSX'], ['js', 'JavaScript'], ['javascript', 'JavaScript'],
  ['jsx', 'JSX'], ['ets', 'ArkTS'], ['arkts', 'ArkTS'], ['py', 'Python'], ['python', 'Python'], ['json', 'JSON'],
  ['jsonc', 'JSON'], ['sql', 'SQL'], ['sh', 'Shell'], ['bash', 'Bash'], ['zsh', 'Zsh'], ['shell', 'Shell'],
  ['go', 'Go'], ['golang', 'Go'], ['rs', 'Rust'], ['rust', 'Rust'], ['swift', 'Swift'], ['java', 'Java'],
  ['kt', 'Kotlin'], ['kotlin', 'Kotlin'], ['c', 'C'], ['h', 'C'], ['cpp', 'C++'], ['c++', 'C++'], ['cxx', 'C++'],
  ['cs', 'C#'], ['csharp', 'C#'], ['rb', 'Ruby'], ['ruby', 'Ruby'], ['php', 'PHP'],
  ['yml', 'YAML'], ['yaml', 'YAML'], ['toml', 'TOML'], ['html', 'HTML'], ['xml', 'XML'],
  ['css', 'CSS'], ['scss', 'SCSS'], ['docker', 'Dockerfile'], ['dockerfile', 'Dockerfile'], ['diff', 'Diff'], ['patch', 'Patch']
]);
export function chatCodeLanguageLabel(language: string): string { return languageNames.get(language.toLowerCase()) || language; }

const cLike = new Set('ts tsx typescript js jsx javascript arkts ets go golang rust rs java kt kotlin c h cpp c++ cxx swift cs csharp php'.split(' '));
const keywords = new Set(('async await break case catch class const continue default defer def delete do elif else enum except ' +
  'export extends false finally fn for from func function if impl import in interface let match new None null package ' +
  'private public protected readonly override raise return select self static struct switch throw throws trait true try type typeof undefined ' +
  'var void while with yield as of is pass True False string boolean number int bool val fun go range namespace using echo').split(' '));
const shellKeys = new Set('if then else elif fi case esac for do done in while until function export local return readonly declare'.split(' '));
const sqlKeys = new Set('select from where join left right inner outer on group by limit order asc desc having insert into values update set delete create table as and or is not null true false distinct union all'.split(' '));
const rubyKeys = new Set('def end class module if elsif else unless case when while until for do begin rescue ensure return yield self super true false nil require include attr_reader attr_accessor'.split(' '));
const dockerKeys = new Set('FROM RUN CMD LABEL MAINTAINER EXPOSE ENV ADD COPY ENTRYPOINT VOLUME USER WORKDIR ARG ONBUILD STOPSIGNAL HEALTHCHECK SHELL AS'.split(' '));
const cssKeys = new Set('import media supports keyframes from to important inherit initial unset none auto flex grid block inline'.split(' '));

const cTokens = /\/\/[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|"(?:\\[\s\S]|[^"\\])*"?|'(?:\\[\s\S]|[^'\\])*'?|`(?:\\[\s\S]|[^`\\])*`?|\b(?:0[xX][\da-fA-F]+|\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)\b|[a-zA-Z_$][\w$]*/g;
const hashTokens = /#[^\n]*|"""[\s\S]*?(?:"""|$)|'''[\s\S]*?(?:'''|$)|"(?:\\[\s\S]|[^"\\])*"?|'(?:\\[\s\S]|[^'\\])*'?|\$[a-zA-Z_]\w*|\b\d+(?:\.\d+)?\b|[a-zA-Z_][\w-]*/g;
const sqlTokens = /--[^\n]*|\/\*[\s\S]*?(?:\*\/|$)|'(?:''|[^'])*'?|"(?:""|[^"])*"?|\b\d+(?:\.\d+)?\b|[a-zA-Z_]\w*/g;
const xmlTokens = /<!--[\s\S]*?(?:-->|$)|<\/?[a-zA-Z][\w:-]*|\/?>|"(?:\\[\s\S]|[^"\\])*"?|'(?:\\[\s\S]|[^'\\])*'?|[a-zA-Z_:][\w:.-]*(?==)/g;
const cssTokens = /\/\*[\s\S]*?(?:\*\/|$)|"(?:\\[\s\S]|[^"\\])*"?|'(?:\\[\s\S]|[^'\\])*'?|#[0-9a-fA-F]{3,8}\b|\b\d+(?:\.\d+)?(?:px|vp|fp|em|rem|%|vh|vw|s|ms)?\b|@[a-zA-Z-]+|[a-zA-Z-]+(?=\s*:)|[a-zA-Z_-]+/g;
const plain = (text: string): CodeRun[] => [{ offset: 0, ink: 'plain', text }];

export function chatCodeRuns(text: string, language: string): CodeRun[] {
  if (!text || text.length > 16000) return plain(text);
  const lang = language.toLowerCase().trim().split(/\s+/, 1)[0];
  const runs: CodeRun[] = [];
  const append = (offset: number, value: string, ink: CodeInk): void => {
    if (!value) return;
    const last = runs[runs.length - 1];
    if (last?.ink === ink) last.text += value;
    else runs.push({ offset, text: value, ink });
  };
  if (lang === 'diff' || lang === 'patch') {
    let at = 0;
    for (const line of text.match(/[^\n]*\n|[^\n]+$/g) || []) {
      append(at, line, line.startsWith('+') ? 'added' : line.startsWith('-') ? 'removed' : line.startsWith('@@') ? 'keyword' : 'plain');
      at += line.length;
      if (runs.length > 500) return plain(text);
    }
    return runs;
  }
  const shell = ['sh', 'bash', 'zsh', 'shell'].includes(lang);
  const python = ['py', 'python'].includes(lang);
  const ruby = ['rb', 'ruby'].includes(lang);
  const yaml = ['yml', 'yaml', 'toml'].includes(lang);
  const docker = ['docker', 'dockerfile'].includes(lang);
  const sql = lang === 'sql';
  const json = lang === 'json' || lang === 'jsonc';
  const xml = ['html', 'xml', 'svg'].includes(lang);
  const css = ['css', 'scss'].includes(lang);
  if (!shell && !python && !ruby && !yaml && !docker && !sql && !json && !xml && !css && !cLike.has(lang)) return plain(text);

  const grammar = sql ? sqlTokens : xml ? xmlTokens : css ? cssTokens : (shell || python || ruby || yaml || docker) ? hashTokens : cTokens;
  const words = sql ? sqlKeys : shell ? shellKeys : ruby ? rubyKeys : docker ? dockerKeys : css ? cssKeys : keywords;
  const tokens = new RegExp(grammar.source, 'g');
  let match: RegExpExecArray | null;
  let cursor = 0;
  while ((match = tokens.exec(text)) !== null) {
    const value = match[0];
    const at = match.index;
    let ink: CodeInk = 'plain';
    if (value.startsWith('//') || value.startsWith('/*') || value.startsWith('--') || value.startsWith('<!--') ||
      (value.startsWith('#') && !css)) {
      ink = 'comment';
    } else if (['"', "'", '`'].includes(value[0])) {
      ink = json && /^\s*:/.test(text.slice(tokens.lastIndex)) ? 'keyword' : 'string';
    } else if (xml) {
      if (value.startsWith('<') || value === '>' || value === '/>') ink = 'keyword';
      else ink = 'literal';
    } else if (css) {
      if (value.startsWith('#') || /^\d/.test(value)) ink = 'literal';
      else if (value.startsWith('@') || /^\s*:/.test(text.slice(tokens.lastIndex)) || words.has(value)) ink = 'keyword';
    } else if (/^\d/.test(value) || ['true', 'false', 'null', 'None', 'True', 'False', 'nil'].includes(value) || (shell && value.startsWith('$'))) {
      ink = 'literal';
    } else if (yaml) {
      if (/^\s*[:=]/.test(text.slice(tokens.lastIndex))) ink = 'keyword';
    } else if (!json && words.has(sql ? value.toLowerCase() : docker ? value.toUpperCase() : value)) {
      ink = 'keyword';
    }
    append(cursor, text.slice(cursor, at), 'plain');
    append(at, value, ink);
    cursor = at + value.length;
    if (runs.length > 500) return plain(text);
  }
  append(cursor, text.slice(cursor), 'plain');
  return runs;
}
