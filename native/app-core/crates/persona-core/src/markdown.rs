//! CommonMark + GFM Markdown projection backed by `comrak` for HarmonyOS.
//!
//! Produces the structured block and inline JSON contract consumed by HarmonyOS `Markdown.ts` and
//! `MarkdownText.ets` while disabling single-tilde strikethrough (so numeric ranges like `~14~16 ms`
//! remain literal), enabling CJK-friendly emphasis, keeping unsafe URLs and external images inert,
//! preserving unfinished fenced code as `raw` blocks, extracting bilingual slot markers, and
//! marking CJK thin-space gaps around inline code and file labels.

use std::borrow::Cow;

use comrak::nodes::{AstNode, ListDelimType, ListType, NodeValue, TableAlignment};
use comrak::{Arena, Options, parse_document};
use serde::{Deserialize, Serialize};

const SLOT_OPEN_MARK: char = '\u{E010}';
const SLOT_CLOSE_MARK: char = '\u{E011}';
const INLINE_SENTINEL: char = '\u{E012}';
const MATH_URI_PREFIX: &str = "persona-math:";

fn is_false(value: &bool) -> bool {
    !*value
}

fn is_zero_u8(value: &u8) -> bool {
    *value == 0
}

#[derive(Debug, Clone, Deserialize)]
pub struct Input {
    pub text: String,
    #[serde(default)]
    pub extract_slots: bool,
    #[serde(default)]
    pub inline_only: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Output {
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub blocks: Vec<Block>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub inlines: Vec<Inline>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Block {
    pub kind: &'static str,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub slot_id: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub language: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub marker: String,
    #[serde(default, skip_serializing_if = "is_false")]
    pub ordered: bool,
    #[serde(default, skip_serializing_if = "is_zero_u8")]
    pub level: u8,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub children: Vec<Block>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub items: Vec<Block>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub rows: Vec<TableRow>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub alignments: Vec<&'static str>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub inlines: Vec<Inline>,
}

impl Block {
    fn new(kind: &'static str, source: String) -> Self {
        Self {
            kind,
            source,
            slot_id: String::new(),
            text: String::new(),
            language: String::new(),
            marker: String::new(),
            ordered: false,
            level: 0,
            children: Vec::new(),
            items: Vec::new(),
            rows: Vec::new(),
            alignments: Vec::new(),
            inlines: Vec::new(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct TableRow {
    pub cells: Vec<Vec<Inline>>,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub cell_slot_ids: Vec<String>,
    #[serde(default, skip_serializing_if = "is_false")]
    pub header: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Inline {
    pub kind: &'static str,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub text: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub url: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub source: String,
    #[serde(default, skip_serializing_if = "Vec::is_empty")]
    pub children: Vec<Inline>,
    #[serde(default, skip_serializing_if = "is_false")]
    pub gap_before: bool,
    #[serde(default, skip_serializing_if = "is_false")]
    pub gap_after: bool,
}

impl Inline {
    fn text(text: impl Into<String>) -> Self {
        let text = text.into();
        Self {
            kind: "text",
            source: text.clone(),
            text,
            url: String::new(),
            children: Vec::new(),
            gap_before: false,
            gap_after: false,
        }
    }

    fn container(kind: &'static str, url: String, children: Vec<Inline>, source: String) -> Self {
        Self {
            kind,
            text: String::new(),
            url,
            source,
            children,
            gap_before: false,
            gap_after: false,
        }
    }
}

/// Parses Markdown (or inline-only fragment) into HarmonyOS blocks and inlines.
pub fn project(input: &Input) -> Output {
    if input.text.is_empty() {
        return Output {
            blocks: Vec::new(),
            inlines: Vec::new(),
        };
    }

    let normalized = normalize_newlines(&input.text);
    if input.inline_only {
        return Output {
            blocks: Vec::new(),
            inlines: parse_inline_only(&normalized),
        };
    }

    let lines: Vec<&str> = normalized.split('\n').collect();
    let escaped = escape_single_tildes(&normalized);
    let arena = Arena::new();
    let options = parser_options(false);
    let root = parse_document(&arena, escaped.as_ref(), &options);

    let blocks = convert_children(root, &lines, input.extract_slots, 0);
    Output {
        blocks,
        inlines: Vec::new(),
    }
}

fn parser_options(ignore_setext: bool) -> Options<'static> {
    let mut options = Options::default();
    options.extension.strikethrough = true;
    options.extension.table = true;
    options.extension.autolink = true;
    options.extension.tasklist = true;
    options.extension.cjk_friendly_emphasis = true;
    options.parse.ignore_setext = ignore_setext;
    options.render.sourcepos = true;
    options
}

fn normalize_newlines(text: &str) -> Cow<'_, str> {
    if !text.as_bytes().contains(&b'\r') {
        return Cow::Borrowed(text);
    }
    let mut out = String::with_capacity(text.len());
    let mut chars = text.chars().peekable();
    while let Some(ch) = chars.next() {
        if ch == '\r' {
            if chars.peek() == Some(&'\n') {
                chars.next();
            }
            out.push('\n');
        } else {
            out.push(ch);
        }
    }
    Cow::Owned(out)
}

fn parse_inline_only(normalized: &str) -> Vec<Inline> {
    let escaped = escape_single_tildes(normalized);
    let guarded = guard_inline_lines(escaped.as_ref());
    let arena = Arena::new();
    let options = parser_options(true);
    let root = parse_document(&arena, &guarded, &options);

    let mut inlines = Vec::new();
    let mut first_block = true;
    for child in root.children() {
        if !first_block {
            append_plain(&mut inlines, "\n");
        }
        first_block = false;
        collect_block_as_inlines(child, &mut inlines);
    }
    strip_inline_sentinels(&mut inlines);
    mark_code_gaps(&mut inlines);
    inlines
}

fn guard_inline_lines(input: &str) -> String {
    let mut out = String::with_capacity(input.len() + 16);
    out.push(INLINE_SENTINEL);
    if !input.starts_with('\n') && !input.is_empty() {
        out.push(' ');
    }
    let chars: Vec<char> = input.chars().collect();
    let mut i = 0;
    let mut code_ticks = 0usize;
    while i < chars.len() {
        let ch = chars[i];
        if ch == '`' {
            let mut n = 1;
            while i + n < chars.len() && chars[i + n] == '`' {
                n += 1;
            }
            code_ticks = if code_ticks == 0 {
                n
            } else if code_ticks == n {
                0
            } else {
                code_ticks
            };
            for _ in 0..n {
                out.push('`');
            }
            i += n;
            continue;
        }
        out.push(ch);
        if ch == '\n' && code_ticks == 0 {
            out.push(INLINE_SENTINEL);
            if i + 1 < chars.len() && chars[i + 1] != '\n' {
                out.push(' ');
            }
        }
        i += 1;
    }
    out
}

fn collect_block_as_inlines<'a>(node: &'a AstNode<'a>, out: &mut Vec<Inline>) {
    match &node.data.borrow().value {
        NodeValue::Paragraph | NodeValue::Heading(_) => {
            let mut inner = convert_inlines(node);
            for item in inner.drain(..) {
                push_inline(out, item);
            }
        }
        NodeValue::CodeBlock(cb) => {
            append_plain(out, cb.literal.trim_end_matches('\n'));
        }
        NodeValue::HtmlBlock(hb) => {
            append_plain(out, hb.literal.trim_end_matches('\n'));
        }
        _ => {
            let mut first = true;
            for child in node.children() {
                if !first {
                    append_plain(out, "\n");
                }
                first = false;
                collect_block_as_inlines(child, out);
            }
        }
    }
}

fn strip_inline_sentinels(nodes: &mut Vec<Inline>) {
    fn strip_from_string(s: &str) -> String {
        let mut out = String::with_capacity(s.len());
        let mut chars = s.chars().peekable();
        while let Some(ch) = chars.next() {
            if ch == INLINE_SENTINEL {
                if chars.peek() == Some(&' ') {
                    chars.next();
                }
            } else {
                out.push(ch);
            }
        }
        out
    }

    for node in nodes.iter_mut() {
        if node.text.contains(INLINE_SENTINEL) {
            node.text = strip_from_string(&node.text);
            node.source = node.text.clone();
        }
        if !node.children.is_empty() {
            strip_inline_sentinels(&mut node.children);
        }
    }
    nodes.retain(|n| n.kind != "text" || !n.text.is_empty());
}

fn convert_children<'a>(
    parent: &'a AstNode<'a>,
    lines: &[&str],
    extract_slots: bool,
    quote_depth: usize,
) -> Vec<Block> {
    let mut blocks = Vec::new();
    for child in parent.children() {
        if let Some(block) = convert_block(child, lines, extract_slots, quote_depth) {
            blocks.push(block);
        }
    }
    blocks
}

fn slice_source(lines: &[&str], start_line: usize, end_line: usize, quote_depth: usize) -> String {
    if lines.is_empty() {
        return String::new();
    }
    let start = start_line.max(1).min(lines.len());
    let end = end_line.max(start).min(lines.len());
    lines[start - 1..=end - 1]
        .iter()
        .map(|line| strip_quote_layers(line, quote_depth))
        .collect::<Vec<_>>()
        .join("\n")
}

fn strip_quote_layers(mut line: &str, layers: usize) -> &str {
    for _ in 0..layers {
        let spaces = line.bytes().take(3).take_while(|b| *b == b' ').count();
        let after_spaces = &line[spaces..];
        if let Some(rest) = after_spaces.strip_prefix('>') {
            line = if let Some(trimmed) = rest.strip_prefix([' ', '\t']) {
                trimmed
            } else {
                rest
            };
        } else {
            break;
        }
    }
    line
}

fn strip_quote_and_spaces(line: &str) -> &str {
    let mut current = line;
    loop {
        let trimmed = current.trim_start_matches([' ', '\t']);
        if let Some(rest) = trimmed.strip_prefix('>') {
            current = rest;
        } else {
            return trimmed;
        }
    }
}

fn is_closed_fenced_block(lines: &[&str], start: usize, end: usize, ch: char, len: usize) -> bool {
    if lines.is_empty() || end <= start || end > lines.len() {
        return false;
    }
    let last_line = lines[end - 1];
    let body = strip_quote_and_spaces(last_line);
    let count = body.chars().take_while(|c| *c == ch).count();
    count >= len && body[count * ch.len_utf8()..].trim().is_empty()
}

fn convert_block<'a>(node: &'a AstNode<'a>, lines: &[&str], extract_slots: bool, quote_depth: usize) -> Option<Block> {
    let sp = node.data.borrow().sourcepos;
    let source = slice_source(lines, sp.start.line, sp.end.line, quote_depth);

    match &node.data.borrow().value {
        NodeValue::Paragraph => {
            let mut inlines = convert_inlines(node);
            let slot_id = if extract_slots {
                extract_slot_from_inlines(&mut inlines)
            } else {
                String::new()
            };
            mark_code_gaps(&mut inlines);
            let mut block = Block::new("paragraph", source);
            block.slot_id = slot_id;
            block.inlines = inlines;
            Some(block)
        }
        NodeValue::Heading(h) => {
            let mut inlines = convert_inlines(node);
            let slot_id = if extract_slots {
                extract_slot_from_inlines(&mut inlines)
            } else {
                String::new()
            };
            mark_code_gaps(&mut inlines);
            let mut block = Block::new("heading", source);
            block.level = h.level;
            block.slot_id = slot_id;
            block.inlines = inlines;
            Some(block)
        }
        NodeValue::CodeBlock(cb) => {
            let fence_char = cb.fence_char as char;
            if cb.fenced && !is_closed_fenced_block(lines, sp.start.line, sp.end.line, fence_char, cb.fence_length) {
                let raw_text = if !lines.is_empty() && sp.end.line == lines.len() && lines.last() == Some(&"") {
                    lines[sp.start.line.saturating_sub(1)..].join("\n")
                } else {
                    source.clone()
                };
                let mut block = Block::new("raw", raw_text.clone());
                block.text = raw_text;
                return Some(block);
            }
            let language = cb.info.trim().split([' ', '\t']).next().unwrap_or("").to_owned();
            let mut block = Block::new("code", source);
            block.language = language;
            block.text = cb.literal.clone();
            Some(block)
        }
        NodeValue::ThematicBreak(_) => Some(Block::new("rule", source)),
        NodeValue::BlockQuote => {
            let mut block = Block::new("quote", source);
            block.children = convert_children(node, lines, extract_slots, quote_depth + 1);
            Some(block)
        }
        NodeValue::List(list) => {
            let ordered = list.list_type == ListType::Ordered;
            let delim = if list.delimiter == ListDelimType::Paren {
                ")"
            } else {
                "."
            };
            let mut block = Block::new("list", source);
            block.ordered = ordered;
            for (idx, item_node) in node.children().enumerate() {
                let item_sp = item_node.data.borrow().sourcepos;
                let item_source = slice_source(lines, item_sp.start.line, item_sp.end.line, quote_depth);
                let marker = match &item_node.data.borrow().value {
                    NodeValue::TaskItem(task) => {
                        if task.symbol.is_some() {
                            "☑".to_owned()
                        } else {
                            "☐".to_owned()
                        }
                    }
                    NodeValue::Item(_) => {
                        if ordered {
                            format!("{}{}", list.start + idx, delim)
                        } else {
                            "•".to_owned()
                        }
                    }
                    _ => "•".to_owned(),
                };
                let mut item = Block::new("list-item", item_source);
                item.marker = marker;
                item.children = convert_children(item_node, lines, extract_slots, quote_depth);
                block.items.push(item);
            }
            Some(block)
        }
        NodeValue::Table(tbl) => {
            let alignments: Vec<&'static str> = tbl
                .alignments
                .iter()
                .map(|a| match a {
                    TableAlignment::Center => "center",
                    TableAlignment::Right => "end",
                    TableAlignment::Left | TableAlignment::None => "start",
                })
                .collect();
            let col_count = alignments.len().max(1);
            let mut rows = Vec::new();
            for row_node in node.children() {
                let NodeValue::TableRow(row_meta) = &row_node.data.borrow().value else {
                    continue;
                };
                let mut cells = Vec::with_capacity(col_count);
                let mut cell_slot_ids = Vec::with_capacity(col_count);
                for cell_node in row_node.children() {
                    if cells.len() >= col_count {
                        break;
                    }
                    let mut inlines = convert_inlines(cell_node);
                    let slot_id = if extract_slots {
                        extract_slot_from_inlines(&mut inlines)
                    } else {
                        String::new()
                    };
                    mark_code_gaps(&mut inlines);
                    cells.push(inlines);
                    cell_slot_ids.push(slot_id);
                }
                while cells.len() < col_count {
                    cells.push(Vec::new());
                    cell_slot_ids.push(String::new());
                }
                rows.push(TableRow {
                    cells,
                    cell_slot_ids,
                    header: row_meta.header,
                });
            }
            let mut block = Block::new("table", source);
            block.alignments = alignments;
            block.rows = rows;
            Some(block)
        }
        NodeValue::HtmlBlock(hb) => {
            let text = hb.literal.trim_end_matches('\n').to_owned();
            let mut block = Block::new("paragraph", source);
            if !text.is_empty() {
                block.inlines = vec![Inline::text(text)];
            }
            Some(block)
        }
        _ => {
            let children = convert_children(node, lines, extract_slots, quote_depth);
            if children.is_empty() {
                None
            } else if children.len() == 1 {
                children.into_iter().next()
            } else {
                let mut block = Block::new("quote", source);
                block.children = children;
                Some(block)
            }
        }
    }
}

fn inert_open_tag(html: &str) -> Option<&'static str> {
    let trimmed = html.trim();
    if !trimmed.starts_with('<') || trimmed.starts_with("</") || trimmed.ends_with("/>") || !trimmed.ends_with('>') {
        return None;
    }
    let after_lt = &trimmed[1..];
    let name_len = after_lt
        .bytes()
        .take_while(|b| b.is_ascii_alphanumeric() || *b == b'-')
        .count();
    if name_len == 0 {
        return None;
    }
    let name = &after_lt[..name_len];
    let rest = &after_lt[name_len..];
    if let Some(next) = rest.chars().next()
        && !matches!(next, '>' | ' ' | '\t' | '\n' | '\r' | '/')
    {
        return None;
    }
    match name.to_ascii_lowercase().as_str() {
        "script" => Some("script"),
        "style" => Some("style"),
        "iframe" => Some("iframe"),
        "object" => Some("object"),
        "embed" => Some("embed"),
        _ => None,
    }
}

fn inert_close_tag(html: &str) -> Option<&'static str> {
    let trimmed = html.trim();
    let rest = trimmed.strip_prefix("</")?.strip_suffix('>')?;
    let name = rest.trim();
    match name.to_ascii_lowercase().as_str() {
        "script" => Some("script"),
        "style" => Some("style"),
        "iframe" => Some("iframe"),
        "object" => Some("object"),
        "embed" => Some("embed"),
        _ => None,
    }
}

fn is_br_tag(html: &str) -> bool {
    let trimmed = html.trim();
    let Some(inner) = trimmed.strip_prefix('<').and_then(|s| s.strip_suffix('>')) else {
        return false;
    };
    let inner = inner.trim_end();
    let inner = inner.strip_suffix('/').unwrap_or(inner).trim();
    inner.eq_ignore_ascii_case("br")
}

fn has_matching_inert_close<'a>(mut cursor: Option<&'a AstNode<'a>>, tag: &str) -> bool {
    while let Some(node) = cursor {
        if let NodeValue::HtmlInline(html) = &node.data.borrow().value
            && inert_close_tag(html) == Some(tag)
        {
            return true;
        }
        cursor = node.next_sibling();
    }
    false
}

fn convert_inlines<'a>(parent: &'a AstNode<'a>) -> Vec<Inline> {
    let mut out = Vec::new();
    let mut inert_stack: Vec<&'static str> = Vec::new();

    for child in parent.children() {
        if let NodeValue::HtmlInline(html) = &child.data.borrow().value {
            if let Some(close_tag) = inert_close_tag(html)
                && inert_stack.last() == Some(&close_tag)
            {
                inert_stack.pop();
                append_plain(&mut out, html);
                continue;
            }
            if inert_stack.is_empty()
                && let Some(open_tag) = inert_open_tag(html)
                && has_matching_inert_close(child.next_sibling(), open_tag)
            {
                inert_stack.push(open_tag);
                append_plain(&mut out, html);
                continue;
            }
        }

        if !inert_stack.is_empty() {
            append_plain(&mut out, &flatten_raw_inline(child));
            continue;
        }

        match &child.data.borrow().value {
            NodeValue::Text(text) => append_plain(&mut out, text),
            NodeValue::SoftBreak | NodeValue::LineBreak => append_plain(&mut out, "\n"),
            NodeValue::EscapedTag(tag) => append_plain(&mut out, tag),
            NodeValue::Code(code) => {
                push_inline(
                    &mut out,
                    Inline {
                        kind: "code",
                        text: code.literal.clone(),
                        url: String::new(),
                        source: format!("`{}`", code.literal),
                        children: Vec::new(),
                        gap_before: false,
                        gap_after: false,
                    },
                );
            }
            NodeValue::HtmlInline(html) => {
                if is_br_tag(html) {
                    append_plain(&mut out, "\n");
                } else {
                    append_plain(&mut out, html);
                }
            }
            NodeValue::Strong(_) => {
                let children = convert_inlines(child);
                push_inline(
                    &mut out,
                    Inline::container("bold", String::new(), children, String::new()),
                );
            }
            NodeValue::Emph(_) => {
                let children = convert_inlines(child);
                push_inline(
                    &mut out,
                    Inline::container("italic", String::new(), children, String::new()),
                );
            }
            NodeValue::Strikethrough(_) => {
                let children = convert_inlines(child);
                push_inline(
                    &mut out,
                    Inline::container("strikethrough", String::new(), children, String::new()),
                );
            }
            NodeValue::Image(link) => {
                let alt_inlines = convert_inlines(child);
                let plain_alt = inline_plain_text(&alt_inlines);
                if let Some(tex) = decode_persona_math_uri(&link.url) {
                    push_inline(
                        &mut out,
                        Inline {
                            kind: "math",
                            text: tex,
                            url: link.url.clone(),
                            source: format!("![{plain_alt}]({})", link.url),
                            children: alt_inlines,
                            gap_before: false,
                            gap_after: false,
                        },
                    );
                } else if !local_image_destination(&link.url).is_empty() {
                    push_inline(
                        &mut out,
                        Inline::container(
                            "image",
                            link.url.clone(),
                            alt_inlines,
                            format!("![{plain_alt}]({})", link.url),
                        ),
                    );
                } else {
                    append_plain(&mut out, &format!("![{plain_alt}]({})", link.url));
                }
            }
            NodeValue::Link(link) => {
                convert_link(child, link, &mut out);
            }
            _ => {
                let children = convert_inlines(child);
                for item in children {
                    push_inline(&mut out, item);
                }
            }
        }
    }
    out
}

fn convert_link<'a>(node: &'a AstNode<'a>, link: &comrak::nodes::NodeLink, out: &mut Vec<Inline>) {
    let children = convert_inlines(node);
    let plain_label = inline_plain_text(&children);

    if children.len() == 1 && children[0].kind == "text" {
        let raw = &children[0].text;
        if link.url.strip_prefix("mailto:") == Some(raw.as_str())
            || (raw.eq_ignore_ascii_case(&link.url) && link.url.to_ascii_lowercase().starts_with("ftp://"))
        {
            append_plain(out, raw);
            return;
        }
        if link.url.strip_prefix("http://") == Some(raw.as_str()) && raw.starts_with("www.") {
            let trimmed_raw = trim_ascii_url_candidate(raw);
            let clean = trim_bare_url(trimmed_raw);
            let url = format!("http://{clean}");
            if safe_http_url(&url) {
                push_inline(
                    out,
                    Inline::container("link", url, vec![Inline::text(clean)], clean.to_owned()),
                );
                append_plain(out, &raw[clean.len()..]);
            } else {
                append_plain(out, raw);
            }
            return;
        }
        if raw.eq_ignore_ascii_case(&link.url) && (link.url.starts_with("http://") || link.url.starts_with("https://"))
        {
            let candidate = trim_ascii_url_candidate(raw);
            let clean = trim_bare_url(candidate);
            if safe_http_url(clean) {
                push_inline(
                    out,
                    Inline::container("link", clean.to_owned(), vec![Inline::text(clean)], clean.to_owned()),
                );
                append_plain(out, &raw[clean.len()..]);
            } else {
                append_plain(out, raw);
            }
            return;
        }
    }

    if safe_http_url(&link.url) {
        let source = format!("[{plain_label}]({})", link.url);
        push_inline(out, Inline::container("link", link.url.clone(), children, source));
    } else if !markdown_file_path(&link.url).is_empty() || !local_image_destination(&link.url).is_empty() {
        let source = format!("[{plain_label}]({})", link.url);
        push_inline(out, Inline::container("file", link.url.clone(), children, source));
    } else {
        append_plain(out, &format!("[{plain_label}]({})", link.url));
    }
}

fn flatten_raw_inline<'a>(node: &'a AstNode<'a>) -> String {
    match &node.data.borrow().value {
        NodeValue::Text(t) => t.to_string(),
        NodeValue::SoftBreak | NodeValue::LineBreak => "\n".to_owned(),
        NodeValue::Code(c) => format!("`{}`", c.literal),
        NodeValue::HtmlInline(h) => h.clone(),
        NodeValue::EscapedTag(t) => (*t).to_owned(),
        _ => node.children().map(flatten_raw_inline).collect(),
    }
}

fn append_plain(nodes: &mut Vec<Inline>, text: &str) {
    if text.is_empty() {
        return;
    }
    if let Some(last) = nodes.last_mut()
        && last.kind == "text"
    {
        last.text.push_str(text);
        last.source.push_str(text);
        return;
    }
    nodes.push(Inline::text(text));
}

fn push_inline(nodes: &mut Vec<Inline>, node: Inline) {
    if node.kind == "text" {
        append_plain(nodes, &node.text);
    } else {
        nodes.push(node);
    }
}

fn inline_plain_text(nodes: &[Inline]) -> String {
    let mut out = String::new();
    for node in nodes {
        match node.kind {
            "text" | "code" | "math" => out.push_str(&node.text),
            _ => out.push_str(&inline_plain_text(&node.children)),
        }
    }
    out
}

fn decode_persona_math_uri(uri: &str) -> Option<String> {
    let encoded = uri.strip_prefix(MATH_URI_PREFIX)?;
    percent_decode_utf8(encoded)
}

fn percent_decode_utf8(input: &str) -> Option<String> {
    let bytes = input.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'%' {
            if i + 2 >= bytes.len() {
                return None;
            }
            let hi = hex_val(bytes[i + 1])?;
            let lo = hex_val(bytes[i + 2])?;
            out.push((hi << 4) | lo);
            i += 3;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8(out).ok()
}

fn hex_val(b: u8) -> Option<u8> {
    match b {
        b'0'..=b'9' => Some(b - b'0'),
        b'a'..=b'f' => Some(b - b'a' + 10),
        b'A'..=b'F' => Some(b - b'A' + 10),
        _ => None,
    }
}

fn trim_ascii_url_candidate(value: &str) -> &str {
    let end = value
        .char_indices()
        .find(|&(_, c)| {
            !c.is_ascii() || (c as u32) > 0x7e || c.is_ascii_whitespace() || matches!(c, '<' | '>' | '"' | '\'' | '`')
        })
        .map_or(value.len(), |(idx, _)| idx);
    &value[..end]
}

fn trim_bare_url(mut result: &str) -> &str {
    const TRAILING_PUNCT: &[char] = &[
        '.', ',', ';', ':', '!', '?', '，', '。', '！', '？', '；', '：', '、', '"', '\'',
    ];
    result = result.trim_end_matches(TRAILING_PUNCT);
    loop {
        let mut changed = false;
        if result.ends_with(')')
            && result.bytes().filter(|b| *b == b')').count() > result.bytes().filter(|b| *b == b'(').count()
        {
            result = &result[..result.len() - 1];
            changed = true;
        }
        if result.ends_with(']')
            && result.bytes().filter(|b| *b == b']').count() > result.bytes().filter(|b| *b == b'[').count()
        {
            result = &result[..result.len() - 1];
            changed = true;
        }
        if result.ends_with('}')
            && result.bytes().filter(|b| *b == b'}').count() > result.bytes().filter(|b| *b == b'{').count()
        {
            result = &result[..result.len() - 1];
            changed = true;
        }
        if !changed {
            return result;
        }
    }
}

fn safe_http_url(value: &str) -> bool {
    let Some(rest) = value
        .strip_prefix("https://")
        .or_else(|| value.strip_prefix("http://"))
        .or_else(|| {
            let lower_prefix: String = value.chars().take(8).collect();
            let lower = lower_prefix.to_ascii_lowercase();
            if lower.starts_with("https://") {
                Some(&value[8..])
            } else if lower.starts_with("http://") {
                Some(&value[7..])
            } else {
                None
            }
        })
    else {
        return false;
    };
    if value
        .chars()
        .any(|c| matches!(c as u32, 0x00..=0x20 | 0x7f) || matches!(c, '<' | '>' | '"' | '\'' | '\\'))
    {
        return false;
    }
    let authority = rest.split(['/', '?', '#']).next().unwrap_or("");
    let host = match authority.rfind('@') {
        Some(at) => &authority[at + 1..],
        None => authority,
    };
    !host.is_empty() && !host.starts_with(':') && !host.starts_with('.') && !host.ends_with('.')
}

fn strip_line_column_suffix(dest: &str) -> &str {
    // Strip trailing `:<line>(:<col>)?` or `#L<line>(-L?<line>)?`
    if let Some(hash_idx) = dest.rfind("#L") {
        let suffix = &dest[hash_idx + 2..];
        if let Some((start_str, end_opt)) = suffix.split_once('-') {
            let end_str = end_opt.strip_prefix('L').unwrap_or(end_opt);
            if is_positive_digits(start_str) && is_positive_digits(end_str) {
                return &dest[..hash_idx];
            }
        } else if is_positive_digits(suffix) {
            return &dest[..hash_idx];
        }
    }
    if let Some(colon1) = dest.rfind(':') {
        let tail1 = &dest[colon1 + 1..];
        if is_positive_digits(tail1) {
            let before = &dest[..colon1];
            if let Some(colon2) = before.rfind(':')
                && is_positive_digits(&before[colon2 + 1..])
            {
                return &before[..colon2];
            }
            return before;
        }
    }
    dest
}

fn is_positive_digits(s: &str) -> bool {
    let mut chars = s.chars();
    let Some(first) = chars.next() else {
        return false;
    };
    ('1'..='9').contains(&first) && chars.all(|c| c.is_ascii_digit())
}

fn markdown_file_path(destination: &str) -> &str {
    if destination.is_empty()
        || destination.starts_with("//")
        || destination
            .chars()
            .any(|c| matches!(c as u32, 0x00..=0x1f | 0x7f) || matches!(c, '\\' | '<' | '>' | '?' | '"' | '%'))
    {
        return "";
    }
    let path = strip_line_column_suffix(destination);
    if path.contains(':') || path.contains('#') || path.split('/').any(|seg| seg == "..") {
        return "";
    }
    let name = path.rsplit('/').next().unwrap_or(path);
    let Some((stem, ext)) = name.rsplit_once('.') else {
        return "";
    };
    if stem.is_empty() || ext.is_empty() || ext.len() > 16 {
        return "";
    }
    let mut ext_chars = ext.chars();
    let first_ok = ext_chars.next().is_some_and(|c| c.is_ascii_alphanumeric());
    let rest_ok = ext_chars.all(|c| c.is_ascii_alphanumeric() || matches!(c, '_' | '+' | '-'));
    if first_ok && rest_ok { path } else { "" }
}

fn has_blocked_image_percent_escape(url: &str) -> bool {
    let bytes = url.as_bytes();
    for i in 0..bytes.len().saturating_sub(2) {
        if bytes[i] == b'%' {
            let pair = [bytes[i + 1].to_ascii_lowercase(), bytes[i + 2].to_ascii_lowercase()];
            if matches!(&pair, b"2f" | b"5c" | b"2e" | b"25") {
                return true;
            }
        }
    }
    false
}

fn local_image_destination(url: &str) -> String {
    let lower = url.to_ascii_lowercase();
    let valid_ext = [".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".heif"]
        .iter()
        .any(|ext| lower.ends_with(ext));
    if !valid_ext || has_blocked_image_percent_escape(url) {
        return String::new();
    }
    let Some(decoded) = percent_decode_utf8(url) else {
        return String::new();
    };
    let unescaped = decoded.replace("\\(", "(").replace("\\)", ")");
    markdown_file_path(&unescaped).to_owned()
}

fn extract_slot_from_inlines(inlines: &mut Vec<Inline>) -> String {
    let Some(last) = inlines.last_mut() else {
        return String::new();
    };
    if last.kind != "text" {
        return String::new();
    }
    let Some(close_at) = last.text.rfind(SLOT_CLOSE_MARK) else {
        return String::new();
    };
    let Some(open_at) = last.text[..close_at].rfind(SLOT_OPEN_MARK) else {
        return String::new();
    };
    let id = last.text[open_at + SLOT_OPEN_MARK.len_utf8()..close_at].trim();
    if id.is_empty() || id.chars().count() > 64 {
        return String::new();
    }
    let after = &last.text[close_at + SLOT_CLOSE_MARK.len_utf8()..];
    if !after.trim().is_empty() {
        return String::new();
    }
    let slot_id = id.to_owned();
    let before = &last.text[..open_at];
    let clean_before = before.strip_suffix(' ').unwrap_or(before);
    let clean = format!("{clean_before}{after}");
    if clean.is_empty() {
        inlines.pop();
    } else {
        last.text = clean.clone();
        last.source = clean;
    }
    slot_id
}

fn cjk_letter(ch: Option<char>) -> bool {
    let Some(ch) = ch else {
        return false;
    };
    let code = ch as u32;
    if code == 0x30fb || code == 0x30fc {
        return false;
    }
    matches!(
        code,
        0x1100..=0x11ff
            | 0x3040..=0x30ff
            | 0x3100..=0x318f
            | 0x31f0..=0x31ff
            | 0x3400..=0x4dbf
            | 0x4e00..=0x9fff
            | 0xac00..=0xd7af
            | 0xf900..=0xfaff
            | 0xff66..=0xff9f
            | 0x20000..=0x3ffff
    )
}

fn mark_code_gaps(nodes: &mut [Inline]) {
    fn snapshot_leaves(parts: &[Inline], out: &mut Vec<(bool, Option<char>, Option<char>)>) {
        for node in parts {
            if matches!(node.kind, "bold" | "italic" | "strikethrough" | "link") {
                snapshot_leaves(&node.children, out);
            } else {
                let is_target = matches!(node.kind, "code" | "file");
                if node.kind == "code" {
                    out.push((is_target, None, None));
                } else {
                    let s = if node.kind == "text" {
                        Cow::Borrowed(node.text.as_str())
                    } else {
                        Cow::Owned(inline_plain_text(&node.children))
                    };
                    let mut chars = s.chars();
                    let first = chars.next();
                    let last = chars.next_back().or(first);
                    out.push((is_target, first, last));
                }
            }
        }
    }

    fn apply_leaves(parts: &mut [Inline], gaps: &[(bool, bool)], idx: &mut usize) {
        for node in parts.iter_mut() {
            if matches!(node.kind, "bold" | "italic" | "strikethrough" | "link") {
                apply_leaves(&mut node.children, gaps, idx);
            } else {
                let (before, after) = gaps[*idx];
                *idx += 1;
                if matches!(node.kind, "code" | "file") {
                    node.gap_before = before;
                    node.gap_after = after;
                }
            }
        }
    }

    let mut leaves = Vec::new();
    snapshot_leaves(nodes, &mut leaves);
    if leaves.is_empty() {
        return;
    }
    let mut gaps = Vec::with_capacity(leaves.len());
    for i in 0..leaves.len() {
        if leaves[i].0 {
            let before = if i > 0 { leaves[i - 1].2 } else { None };
            let after = if i + 1 < leaves.len() { leaves[i + 1].1 } else { None };
            gaps.push((cjk_letter(before), cjk_letter(after)));
        } else {
            gaps.push((false, false));
        }
    }
    let mut idx = 0;
    apply_leaves(nodes, &gaps, &mut idx);
}

// ---------------------------------------------------------------------------
// Single-tilde escape pass (mirrors Apple's SingleTildeEscape.swift)
// Never adds or deletes `\n`, preserving exact 1-based line numbers for sourcepos.
// ---------------------------------------------------------------------------

#[derive(Clone, Copy)]
struct FenceMarker {
    ch: char,
    len: usize,
}

impl FenceMarker {
    fn opening(line: &str) -> Option<Self> {
        let mut chars = line.chars();
        let ch = chars.next()?;
        if !matches!(ch, '`' | '~') {
            return None;
        }
        let len = 1 + chars.take_while(|c| *c == ch).count();
        if len < 3 {
            return None;
        }
        let suffix = &line[len * ch.len_utf8()..];
        if ch == '`' && suffix.contains('`') {
            return None;
        }
        Some(Self { ch, len })
    }

    fn is_closed_by(self, line: &str) -> bool {
        let len = line.chars().take_while(|c| *c == self.ch).count();
        if len < self.len {
            return false;
        }
        line[len * self.ch.len_utf8()..]
            .chars()
            .all(|c| matches!(c, ' ' | '\t'))
    }
}

fn escape_single_tildes(text: &str) -> Cow<'_, str> {
    if !text.as_bytes().contains(&b'~') {
        return Cow::Borrowed(text);
    }

    let lines: Vec<&str> = text.split('\n').collect();
    let mut out: Vec<Cow<'_, str>> = Vec::with_capacity(lines.len());
    let mut changed = false;

    let mut fence: Option<(FenceMarker, usize)> = None;
    let mut math_end: Option<&'static str> = None;
    let mut in_list = false;
    let mut in_code = false;
    let mut after_blank = true;
    let mut after_text = false;

    for line in lines {
        let trimmed = trim_block_line(line);

        if let Some((open, quotes)) = fence {
            let (depth, inner) = unquoted_trimmed(trimmed, quotes);
            if depth == quotes {
                if open.is_closed_by(inner) {
                    fence = None;
                }
                out.push(Cow::Borrowed(line));
                continue;
            }
            fence = None;
        }

        if let Some(end) = math_end {
            if trimmed == end {
                math_end = None;
            }
            out.push(Cow::Borrowed(line));
            continue;
        }

        if trimmed.is_empty() {
            after_blank = true;
            after_text = false;
            out.push(Cow::Borrowed(line));
            continue;
        }

        let indent = leading_indent_cols(line);
        if indent >= 4 && !in_list && (in_code || !after_text) {
            in_code = true;
            after_blank = false;
            out.push(Cow::Borrowed(line));
            continue;
        }
        in_code = false;

        let was_blank = after_blank;
        after_blank = false;
        after_text = false;
        if list_content(trimmed).is_some() {
            in_list = true;
        } else if was_blank && indent == 0 {
            in_list = false;
        }

        let (quotes, quoted) = unquoted_trimmed(trimmed, usize::MAX);
        if (indent < 4 || in_list || quotes > 0)
            && let Some(open) = FenceMarker::opening(list_content(quoted).unwrap_or(quoted))
        {
            fence = Some((open, quotes));
            out.push(Cow::Borrowed(line));
            continue;
        }

        if trimmed == "$$" || trimmed == "\\[" {
            math_end = Some(if trimmed == "$$" { "$$" } else { "\\]" });
            out.push(Cow::Borrowed(line));
            continue;
        }

        if (trimmed.starts_with("$$") && trimmed.ends_with("$$") && trimmed.len() > 4)
            || (trimmed.starts_with("\\[") && trimmed.ends_with("\\]") && trimmed.len() > 4)
        {
            out.push(Cow::Borrowed(line));
            continue;
        }

        if is_link_reference_definition(quoted, if quotes > 0 { 0 } else { indent }) {
            out.push(Cow::Borrowed(line));
            continue;
        }

        after_text = !trimmed.starts_with('#');

        if let Some(escaped_line) = escape_line(line) {
            changed = true;
            out.push(Cow::Owned(escaped_line));
        } else {
            out.push(Cow::Borrowed(line));
        }
    }

    if !changed {
        return Cow::Borrowed(text);
    }
    Cow::Owned(out.join("\n"))
}

fn escape_line(line: &str) -> Option<String> {
    if !line.as_bytes().contains(&b'~') {
        return None;
    }

    let c: Vec<char> = line.chars().collect();
    let skip = inline_math_skip_mask(&c);
    let mut out: Vec<char> = Vec::new();
    let mut copied_until = 0;
    let mut i = 0;

    while i < c.len() {
        if skip[i] {
            i += 1;
            continue;
        }
        match c[i] {
            '\\' => {
                i = (i + 2).min(c.len());
            }
            '`' => {
                let n = unskipped_run('`', &c, i, &skip);
                if let Some(close) = closing_backtick_run(n, &c, i + n) {
                    i = close + n;
                } else {
                    i += n;
                }
            }
            '<' => {
                if let Some(end) = html_or_autolink_end(&c, i) {
                    i = end;
                } else {
                    i += 1;
                }
            }
            ']' => {
                if i + 1 < c.len()
                    && c[i + 1] == '('
                    && let Some(end) = inline_link_destination_end(&c, i + 1)
                {
                    i = end;
                } else {
                    i += 1;
                }
            }
            'h' | 'H' | 'w' | 'W' => {
                if let Some(end) = url_end(&c, i) {
                    i = end;
                } else {
                    i += 1;
                }
            }
            '~' => {
                let n = unskipped_run('~', &c, i, &skip);
                if n == 1 {
                    if out.is_empty() {
                        out.reserve(c.len() + 4);
                    }
                    if copied_until < i {
                        out.extend_from_slice(&c[copied_until..i]);
                    }
                    out.push('\\');
                    out.push('~');
                    copied_until = i + 1;
                }
                i += n;
            }
            _ => i += 1,
        }
    }

    if out.is_empty() {
        return None;
    }
    if copied_until < c.len() {
        out.extend_from_slice(&c[copied_until..]);
    }
    Some(out.into_iter().collect())
}

fn inline_math_skip_mask(c: &[char]) -> Vec<bool> {
    let mut skip = vec![false; c.len()];
    let mut i = 0;
    let mut tick = 0usize;
    while i < c.len() {
        if c[i] == '`' {
            let mut n = 0;
            while i + n < c.len() && c[i + n] == '`' {
                n += 1;
            }
            tick = if tick == 0 {
                n
            } else if tick == n {
                0
            } else {
                tick
            };
            i += n;
            continue;
        }
        if tick > 0 {
            i += 1;
            continue;
        }
        if c[i] == '\\' && i + 1 < c.len() {
            if c[i + 1] == '('
                && let Some(rel_end) = c[i + 2..].windows(2).position(|w| w == ['\\', ')'])
            {
                let end = i + 2 + rel_end;
                if c[i + 2..end].iter().any(|ch| !ch.is_whitespace()) {
                    for flag in &mut skip[i..end + 2] {
                        *flag = true;
                    }
                }
                i = end + 2;
                continue;
            }
            i += 2;
            continue;
        }
        if c[i] == '$' && i + 1 < c.len() && c[i + 1] != '$' && !matches!(c[i + 1], ' ' | '\t') {
            let mut j = i + 1;
            let mut close = None;
            while j < c.len() {
                if c[j] == '\\' {
                    j += 2;
                    continue;
                }
                if c[j] == '$' {
                    let after_digit = j + 1 < c.len() && c[j + 1].is_ascii_digit();
                    if !matches!(c[j - 1], ' ' | '\t') && !after_digit && (j + 1 >= c.len() || c[j + 1] != '$') {
                        close = Some(j);
                    }
                    break;
                }
                j += 1;
            }
            if let Some(end) = close
                && end > i + 1
            {
                let inner = &c[i + 1..end];
                let has_wide = inner
                    .iter()
                    .any(|ch| matches!(*ch as u32, 0x3000..=0x9fff | 0xff00..=0xffef));
                let has_text_cmd = inner.windows(5).any(|w| w == ['\\', 't', 'e', 'x', 't']);
                if inner.len() <= 400 && (!has_wide || has_text_cmd) {
                    for flag in &mut skip[i..=end] {
                        *flag = true;
                    }
                    i = end + 1;
                    continue;
                }
            }
        }
        i += 1;
    }
    skip
}

fn unskipped_run(target: char, c: &[char], start: usize, skip: &[bool]) -> usize {
    let mut j = start;
    while j < c.len() && c[j] == target && !skip[j] {
        j += 1;
    }
    j - start
}

fn closing_backtick_run(count: usize, c: &[char], from: usize) -> Option<usize> {
    let mut j = from;
    while j < c.len() {
        if c[j] != '`' {
            j += 1;
            continue;
        }
        let mut n = 0;
        while j + n < c.len() && c[j + n] == '`' {
            n += 1;
        }
        if n == count {
            return Some(j);
        }
        j += n;
    }
    None
}

fn html_or_autolink_end(c: &[char], start: usize) -> Option<usize> {
    let count = c.len();
    if start + 2 >= count {
        return None;
    }
    if start + 6 < count && c[start + 1] == '!' && c[start + 2] == '-' && c[start + 3] == '-' {
        let mut k = start + 4;
        while k + 2 < count {
            if c[k] == '-' && c[k + 1] == '-' && c[k + 2] == '>' {
                return Some(k + 3);
            }
            k += 1;
        }
    }

    let mut k = start + 1;
    let mut saw_colon = false;
    let mut saw_at = false;
    let mut valid_autolink = true;
    while k < count && c[k] != '>' {
        let ch = c[k];
        if ch.is_whitespace() || ch == '<' {
            valid_autolink = false;
            break;
        }
        if ch == ':' {
            saw_colon = true;
        }
        if ch == '@' {
            saw_at = true;
        }
        k += 1;
    }
    if valid_autolink && k < count && c[k] == '>' && k > start + 2 {
        let inner = &c[start + 1..k];
        if saw_colon && is_uri_scheme_autolink(inner) {
            return Some(k + 1);
        }
        if saw_at && is_email_autolink(inner) {
            return Some(k + 1);
        }
    }

    let is_close = c[start + 1] == '/';
    let mut p = if is_close { start + 2 } else { start + 1 };
    if p >= count || !c[p].is_ascii_alphabetic() {
        return None;
    }
    p += 1;
    while p < count && (c[p].is_ascii_alphanumeric() || c[p] == '-') {
        p += 1;
    }
    if p >= count {
        return None;
    }
    if is_close {
        while p < count && matches!(c[p], ' ' | '\t') {
            p += 1;
        }
        return (p < count && c[p] == '>').then_some(p + 1);
    }
    if !matches!(c[p], '>' | '/' | ' ' | '\t') {
        return None;
    }
    let mut quote: Option<char> = None;
    while p < count {
        let ch = c[p];
        if let Some(q) = quote {
            if ch == q {
                quote = None;
            }
        } else if ch == '"' || ch == '\'' {
            quote = Some(ch);
        } else if ch == '>' {
            return Some(p + 1);
        } else if ch == '<' {
            return None;
        }
        p += 1;
    }
    None
}

fn is_uri_scheme_autolink(inner: &[char]) -> bool {
    let Some(first) = inner.first() else {
        return false;
    };
    if !first.is_ascii_alphabetic() {
        return false;
    }
    let Some(colon) = inner.iter().position(|ch| *ch == ':') else {
        return false;
    };
    if !(2..=32).contains(&colon) {
        return false;
    }
    inner[..colon]
        .iter()
        .all(|ch| ch.is_ascii_alphanumeric() || matches!(*ch, '+' | '.' | '-'))
}

fn is_email_autolink(inner: &[char]) -> bool {
    let Some(at) = inner.iter().position(|ch| *ch == '@') else {
        return false;
    };
    if at == 0 || at + 1 >= inner.len() {
        return false;
    }
    let local = &inner[..at];
    let domain = &inner[at + 1..];
    let local_ok = local
        .iter()
        .all(|ch| ch.is_ascii_alphanumeric() || "!#$%&'*+/=?^_`{|}~.-".contains(*ch));
    if !local_ok {
        return false;
    }
    let (Some(first), Some(last)) = (domain.first(), domain.last()) else {
        return false;
    };
    if !first.is_ascii_alphanumeric() || !last.is_ascii_alphanumeric() {
        return false;
    }
    domain
        .iter()
        .all(|ch| ch.is_ascii_alphanumeric() || matches!(*ch, '-' | '.'))
}

fn inline_link_destination_end(c: &[char], open_paren: usize) -> Option<usize> {
    let mut k = open_paren + 1;
    while k < c.len() && matches!(c[k], ' ' | '\t') {
        k += 1;
    }
    if k >= c.len() {
        return None;
    }
    if c[k] == '<' {
        k += 1;
        while k < c.len() {
            if c[k] == '\\' && k + 1 < c.len() {
                k += 2;
            } else if c[k] == '>' {
                k += 1;
                break;
            } else if c[k] == '<' {
                return None;
            } else {
                k += 1;
            }
        }
        if k > open_paren + 2 && c.get(k.wrapping_sub(1)) == Some(&'>') {
            return finish_link_title_and_close(c, k);
        }
        return None;
    }
    let mut depth = 1usize;
    while k < c.len() {
        let ch = c[k];
        if ch == '\\' && k + 1 < c.len() {
            k += 2;
        } else if ch == '(' {
            depth += 1;
            k += 1;
        } else if ch == ')' {
            depth -= 1;
            if depth == 0 {
                return Some(k + 1);
            }
            k += 1;
        } else if matches!(ch, ' ' | '\t') {
            if depth != 1 {
                return None;
            }
            return finish_link_title_and_close(c, k);
        } else {
            k += 1;
        }
    }
    None
}

fn finish_link_title_and_close(c: &[char], from: usize) -> Option<usize> {
    let mut k = from;
    while k < c.len() && matches!(c[k], ' ' | '\t') {
        k += 1;
    }
    if k >= c.len() {
        return None;
    }
    if c[k] == ')' {
        return Some(k + 1);
    }
    let opener = c[k];
    if !matches!(opener, '"' | '\'' | '(') {
        return None;
    }
    let closer = if opener == '(' { ')' } else { opener };
    k += 1;
    while k < c.len() {
        if c[k] == '\\' && k + 1 < c.len() {
            k += 2;
        } else if c[k] == closer {
            k += 1;
            while k < c.len() && matches!(c[k], ' ' | '\t') {
                k += 1;
            }
            return (k < c.len() && c[k] == ')').then_some(k + 1);
        } else if opener == '(' && c[k] == '(' {
            return None;
        } else {
            k += 1;
        }
    }
    None
}

fn url_end(c: &[char], i: usize) -> Option<usize> {
    if i > 0 && c[i - 1].is_ascii_alphanumeric() {
        return None;
    }
    let head: String = c[i..(i + 8).min(c.len())].iter().collect();
    let lower = head.to_ascii_lowercase();
    let scheme_len = if lower.starts_with("https://") {
        8
    } else if lower.starts_with("http://") {
        7
    } else if lower.starts_with("www.") {
        4
    } else {
        return None;
    };
    let mut j = i + scheme_len;
    while j < c.len() && c[j].is_ascii() && !c[j].is_whitespace() && !"<>]`".contains(c[j]) {
        j += 1;
    }
    Some(j)
}

fn trim_block_line(line: &str) -> &str {
    line.trim_matches([' ', '\t', '\r'])
}

fn leading_indent_cols(line: &str) -> usize {
    let mut n = 0;
    for ch in line.chars() {
        match ch {
            ' ' => n += 1,
            '\t' => n += 4,
            _ => break,
        }
    }
    n
}

fn unquoted_trimmed(trimmed: &str, limit: usize) -> (usize, &str) {
    let mut depth = 0;
    let mut rest = trimmed;
    while depth < limit {
        if let Some(after) = rest.strip_prefix('>') {
            rest = after.trim_start_matches([' ', '\t']);
            depth += 1;
        } else {
            break;
        }
    }
    (depth, rest)
}

fn list_content(trimmed: &str) -> Option<&str> {
    let mut rest = trimmed;
    let first = rest.chars().next()?;
    if matches!(first, '-' | '*' | '+') {
        rest = &rest[1..];
    } else {
        let digits = rest.bytes().take_while(|b| b.is_ascii_digit()).count();
        if !(1..=9).contains(&digits) {
            return None;
        }
        rest = &rest[digits..];
        let mark = rest.chars().next()?;
        if !matches!(mark, '.' | ')') {
            return None;
        }
        rest = &rest[1..];
        if rest.is_empty() {
            return Some("");
        }
    }
    let next = rest.chars().next()?;
    if !matches!(next, ' ' | '\t') {
        return None;
    }
    Some(rest.trim_matches([' ', '\t']))
}

fn is_link_reference_definition(trimmed: &str, indent: usize) -> bool {
    if indent >= 4 || !trimmed.starts_with('[') {
        return false;
    }
    let c: Vec<char> = trimmed.chars().collect();
    let mut i = 1;
    let mut has_non_space = false;
    while i < c.len() {
        if c[i] == '\\' && i + 1 < c.len() {
            has_non_space = true;
            i += 2;
        } else if c[i] == '[' {
            return false;
        } else if c[i] == ']' {
            if !has_non_space || i + 1 >= c.len() || c[i + 1] != ':' {
                return false;
            }
            let mut k = i + 2;
            while k < c.len() && matches!(c[k], ' ' | '\t') {
                k += 1;
            }
            if k == c.len() {
                return true;
            }
            if c[k] == '<' {
                k += 1;
                while k < c.len() {
                    if c[k] == '\\' && k + 1 < c.len() {
                        k += 2;
                    } else if c[k] == '>' {
                        k += 1;
                        break;
                    } else if c[k] == '<' {
                        return false;
                    } else {
                        k += 1;
                    }
                }
                if k == 0 || c.get(k - 1) != Some(&'>') {
                    return false;
                }
            } else {
                while k < c.len() && !matches!(c[k], ' ' | '\t') {
                    k += 1;
                }
            }
            return finish_link_title_at_eol(&c, k);
        } else {
            if !c[i].is_whitespace() {
                has_non_space = true;
            }
            i += 1;
        }
    }
    false
}

fn finish_link_title_at_eol(c: &[char], from: usize) -> bool {
    let mut k = from;
    while k < c.len() && matches!(c[k], ' ' | '\t') {
        k += 1;
    }
    if k == c.len() {
        return true;
    }
    let opener = c[k];
    if !matches!(opener, '"' | '\'' | '(') {
        return false;
    }
    let closer = if opener == '(' { ')' } else { opener };
    k += 1;
    while k < c.len() {
        if c[k] == '\\' && k + 1 < c.len() {
            k += 2;
        } else if c[k] == closer {
            k += 1;
            while k < c.len() && matches!(c[k], ' ' | '\t') {
                k += 1;
            }
            return k == c.len();
        } else if opener == '(' && c[k] == '(' {
            return false;
        } else {
            k += 1;
        }
    }
    false
}

#[cfg(test)]
mod tests {
    use super::*;

    fn parse(md: &str) -> Vec<Block> {
        project(&Input {
            text: md.to_owned(),
            extract_slots: false,
            inline_only: false,
        })
        .blocks
    }

    fn visible_inlines(nodes: &[Inline]) -> String {
        inline_plain_text(nodes)
    }

    fn visible_text(blocks: &[Block]) -> String {
        let mut pieces = Vec::new();
        for block in blocks {
            match block.kind {
                "paragraph" | "heading" => pieces.push(visible_inlines(&block.inlines)),
                "code" | "raw" => pieces.push(block.text.clone()),
                "quote" => pieces.push(visible_text(&block.children)),
                "list" => {
                    for item in &block.items {
                        pieces.push(visible_text(&item.children));
                    }
                }
                "table" => {
                    for row in &block.rows {
                        let cells: Vec<String> = row.cells.iter().map(|c| visible_inlines(c)).collect();
                        pieces.push(cells.join("\t"));
                    }
                }
                _ => {}
            }
        }
        pieces.join("\n")
    }

    fn collect_struck(nodes: &[Inline], out: &mut Vec<String>) {
        for node in nodes {
            if node.kind == "strikethrough" {
                out.push(visible_inlines(&node.children));
            } else if !node.children.is_empty() {
                collect_struck(&node.children, out);
            }
        }
    }

    fn struck_texts(blocks: &[Block]) -> Vec<String> {
        let mut out = Vec::new();
        for block in blocks {
            collect_struck(&block.inlines, &mut out);
            out.extend(struck_texts(&block.children));
            for item in &block.items {
                out.extend(struck_texts(&item.children));
            }
            for row in &block.rows {
                for cell in &row.cells {
                    collect_struck(cell, &mut out);
                }
            }
        }
        out
    }

    fn link_urls(blocks: &[Block]) -> Vec<String> {
        fn walk_inlines(nodes: &[Inline], out: &mut Vec<String>) {
            for n in nodes {
                if n.kind == "link" {
                    out.push(n.url.clone());
                }
                walk_inlines(&n.children, out);
            }
        }
        let mut out = Vec::new();
        for b in blocks {
            walk_inlines(&b.inlines, &mut out);
            out.extend(link_urls(&b.children));
            for item in &b.items {
                out.extend(link_urls(&item.children));
            }
            for row in &b.rows {
                for cell in &row.cells {
                    walk_inlines(cell, &mut out);
                }
            }
        }
        out
    }

    #[test]
    fn replays_strikethrough_fixture_cases() {
        let raw = include_str!("../../../../../spec/fixtures/markdown/strikethrough.json");
        let doc: serde_json::Value = serde_json::from_str(raw).expect("valid fixture json");
        let cases = doc["cases"].as_array().expect("cases array");
        assert_eq!(cases.len(), 14);
        for case in cases {
            let name = case["name"].as_str().unwrap();
            let md = case["input"]["markdown"].as_str().unwrap();
            let blocks = parse(md);
            let actual_text = visible_text(&blocks);
            let expected_text = case["expected"]["text"].as_str().unwrap();
            assert_eq!(actual_text, expected_text, "{name}: visible text");

            let actual_struck = struck_texts(&blocks);
            let expected_struck: Vec<String> = case["expected"]["struck"]
                .as_array()
                .unwrap()
                .iter()
                .map(|v| v.as_str().unwrap().to_owned())
                .collect();
            assert_eq!(actual_struck, expected_struck, "{name}: struck spans");
        }
    }

    #[test]
    fn cjk_emphasis_and_gaps_match_harmony_contracts() {
        let blocks = parse(
            "# 结果 Results\n\n这是 **粗体** 和 _斜体_，还有 `片段`。\n\n- 第一项\n- 二つ目\n\n> 引用内容\n\n---\n\n| 项目 | 值 |\n| --- | :---: |\n| 结果 | 完了 |",
        );
        let kinds: Vec<&str> = blocks.iter().map(|b| b.kind).collect();
        assert_eq!(kinds, ["heading", "paragraph", "list", "quote", "rule", "table"]);
        assert_eq!(
            blocks[1].inlines.iter().map(|n| n.kind).collect::<Vec<_>>(),
            ["text", "bold", "text", "italic", "text", "code", "text"]
        );
        assert_eq!(blocks[5].alignments, ["start", "center"]);

        let list = parse(
            "- **单 IP 授权查询限制（项 32）：** 在统计期间。\n- **银行账户查询（项 36，`/account/e/info`）：** 约 95 天。",
        );
        let first = &list[0].items[0].children[0].inlines;
        let second = &list[0].items[1].children[0].inlines;
        assert_eq!(first.iter().map(|n| n.kind).collect::<Vec<_>>(), ["bold", "text"]);
        assert_eq!(second.iter().map(|n| n.kind).collect::<Vec<_>>(), ["bold", "text"]);
        assert_eq!(
            second[0].children.iter().map(|n| n.kind).collect::<Vec<_>>(),
            ["text", "code", "text"]
        );
        assert_eq!(second[0].children[1].text, "/account/e/info");

        let gapped = parse("在`internal/workflow`中");
        let code = &gapped[0].inlines[1];
        assert_eq!(code.kind, "code");
        assert!(code.gap_before);
        assert!(code.gap_after);

        let quote = parse("> **引**内");
        assert_eq!(quote[0].kind, "quote");
        assert_eq!(quote[0].children[0].source, "**引**内");
    }

    #[test]
    fn safety_bare_urls_tables_and_unclosed_fences() {
        let source = "[safe](https://example.test/a?q=1) [run](javascript:alert(1)) [data](data:text/html,x) ![image](https://cdn.example.test/p.png) <script>https://evil.test</script>";
        let blocks = parse(source);
        assert_eq!(link_urls(&blocks), ["https://example.test/a?q=1"]);
        let vis = visible_text(&blocks);
        assert!(vis.contains("[run](javascript:alert(1))"));
        assert!(vis.contains("[data](data:text/html,x)"));
        assert!(vis.contains("![image](https://cdn.example.test/p.png)"));
        assert!(vis.contains("<script>https://evil.test</script>"));

        let bare1 = parse("查看 https://example.test/path_(x). 然后结束。");
        assert_eq!(link_urls(&bare1), ["https://example.test/path_(x)"]);
        assert!(visible_text(&bare1).contains("https://example.test/path_(x)."));

        let bare2 = parse("访问 https://example.test/x。结束");
        assert_eq!(link_urls(&bare2), ["https://example.test/x"]);
        assert!(visible_text(&bare2).contains("https://example.test/x。结束"));

        let mail = parse("contact me@example.com.");
        assert_eq!(visible_text(&mail), "contact me@example.com.");
        assert!(link_urls(&mail).is_empty());

        let ftp = parse("ftp://files.example.com/a");
        assert_eq!(visible_text(&ftp), "ftp://files.example.com/a");
        assert!(link_urls(&ftp).is_empty());

        let www = parse("访问 www.example.com/x。结束");
        assert_eq!(link_urls(&www), ["http://www.example.com/x"]);
        assert_eq!(visible_text(&www), "访问 www.example.com/x。结束");

        let www_tilde = parse("visit www.example.com/~user today");
        assert_eq!(link_urls(&www_tilde), ["http://www.example.com/~user"]);
        assert_eq!(visible_text(&www_tilde), "visit www.example.com/~user today");

        let table = parse(
            "| 名称 | 状态 | 说明 |\n| :--- | :---: | ---: |\n| `a\\|b` | 完成 | 较长<br/>说明 |\n| 短行 | 等待 |\n| 多项 | 失败 | `<br>` | 忽略 |",
        );
        assert_eq!(table[0].alignments, ["start", "center", "end"]);
        assert_eq!(table[0].rows[1].cells[0][0].kind, "code");
        assert_eq!(table[0].rows[1].cells[0][0].text, "a|b");
        assert_eq!(visible_inlines(&table[0].rows[1].cells[2]), "较长\n说明");
        assert_eq!(table[0].rows[2].cells.len(), 3);
        assert_eq!(visible_inlines(&table[0].rows[2].cells[2]), "");
        assert_eq!(visible_inlines(&table[0].rows[3].cells[2]), "<br>");

        let unfinished = "```js\nconst value = \"still visible\";";
        let raw_blocks = parse(unfinished);
        assert_eq!(raw_blocks[0].kind, "raw");
        assert_eq!(raw_blocks[0].text, unfinished);
    }

    #[test]
    fn gfm_additions_math_slots_and_inline_only() {
        let tasks =
            parse("- [x] Done\n- [ ] Todo\n\nSee [docs][d].\n\n[d]: https://example.com/docs\n\nTom &amp; Jerry");
        assert_eq!(tasks[0].kind, "list");
        assert_eq!(tasks[0].items[0].marker, "☑");
        assert_eq!(tasks[0].items[1].marker, "☐");
        assert_eq!(link_urls(&tasks), ["https://example.com/docs"]);
        assert_eq!(visible_text(&tasks[2..]), "Tom & Jerry");

        let images = parse(
            "前 **加粗 ![图](fig/a%20b.PNG) 结尾** 后 ![m](persona-math:E%20%3D%20mc%5E2)\n\n![图](<fig/a b.PNG>)",
        );
        let math_node = images[0].inlines.iter().find(|n| n.kind == "math").unwrap();
        assert_eq!(math_node.text, "E = mc^2");
        assert_eq!(images[1].inlines[0].kind, "image");
        assert!(!local_image_destination(&images[1].inlines[0].url).is_empty());

        let slotted = project(&Input {
            text: format!(
                "# Title {SLOT_OPEN_MARK}b0{SLOT_CLOSE_MARK}\n\n| A | B |\n| --- | --- |\n| one {SLOT_OPEN_MARK}t0{SLOT_CLOSE_MARK} | two {SLOT_OPEN_MARK}t1{SLOT_CLOSE_MARK} |"
            ),
            extract_slots: true,
            inline_only: false,
        });
        assert_eq!(slotted.blocks[0].slot_id, "b0");
        assert_eq!(slotted.blocks[1].rows[1].cell_slot_ids, ["t0", "t1"]);
        assert!(!visible_text(&slotted.blocks).contains(SLOT_OPEN_MARK));

        let inline_res = project(&Input {
            text: "- **leading** and # second line".to_owned(),
            extract_slots: false,
            inline_only: true,
        });
        assert_eq!(inline_res.inlines[0].kind, "text");
        assert_eq!(inline_res.inlines[0].text, "- ");
        assert_eq!(inline_res.inlines[1].kind, "bold");
        assert_eq!(inline_res.inlines[2].text, " and # second line");
    }
}
