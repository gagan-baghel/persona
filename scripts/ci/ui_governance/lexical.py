"""Shared collection and object lexemes for the placement checks."""
import re


LEXEME = re.compile(
    r'(?P<comment>//[^\n]*|/\*[\s\S]*?\*/)'
    r"""|"(?:\\.|[^"\\\n])*"|(?<!\w)'(?:\\.|[^'\\\n])*'|\x60(?:\\[\s\S]|[^\\\x60])*\x60"""
    r"|[\w$.-]+|[^\s]"
)
ID = r"""["']([\w:/.-]+)["']"""
ARRAY = r"\[\s*(?:" + ID + r"\s*(?:,\s*" + ID + r"\s*)*,?)?\s*\]"


def source_without_comments(text):
    """Keep string literals and line positions while ignoring actual source comments."""
    return re.sub(LEXEME, lambda token: re.sub(r"[^\n]", " ", token[0]) if token.lastgroup == "comment" else token[0], text)


def tokens(text):
    return [match for match in LEXEME.finditer(text) if match.lastgroup != "comment"]


def closing_tokens(words):
    stack, ends = [], {}
    pairs = {"(": ")", "[": "]", "{": "}"}
    for i, word in enumerate(words):
        if word in pairs:
            stack.append(i)
        elif stack and word == pairs[words[stack[-1]]]:
            ends[stack.pop()] = i
    return ends


def object_fields(words, ends, names):
    """Yield the direct named fields of brace literals, skipping nested values."""
    for start, end in ends.items():
        if words[start] != "{":
            continue
        fields = {}
        field = start + 1
        while field < end:
            delimiter = field
            while delimiter < end and words[delimiter] != ",":
                delimiter = ends.get(delimiter, delimiter) + 1
            if field + 2 < delimiter and words[field] in names and words[field + 1] == ":":
                fields[words[field]] = words[field + 2:delimiter]
            field = delimiter + 1
        if fields:
            yield start, fields


def literal(value):
    if len(value) == 1 and value[0][0] in "'\"`":
        return value[0][1:-1]
    return None
