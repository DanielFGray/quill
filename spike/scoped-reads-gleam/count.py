#!/usr/bin/env python3
"""Counts code lines and annotations in Gleam and Quill files, by one rule.

Usage: count.py <file>...   (prints one row per file, then a total)

- line: a line that is not blank and not only a comment (`//` in Gleam, `--`
  in Quill). Import lines count: a module has to write them.
- word: a run of characters between spaces on a code line. Formatting moves
  words between lines but does not add them, so words compare the two
  languages where `gleam format` spreads a signature over many lines.
- annotation: one written type for one binding. In Gleam, each `name: Type`
  parameter and each `-> Type` return in a `fn` signature, a `@external`
  signature included. In Quill, each typed parameter and each return type of a
  signature line (`name : (a: A) -> R`), and of each member of a `service`.
  A type declaration (`type`, `opaque type`, `fact`, `error`) is not an
  annotation: it introduces a type rather than stating one for a binding.

Lambdas count the same way, so an annotated `fn(x: Int)` literal counts one.
"""
import re
import sys


def code_lines(text, comment):
    return [l for l in text.splitlines() if l.strip() and not l.strip().startswith(comment)]


def gleam_annotations(text):
    # Join each signature: from `fn name(` or `fn(` to the `{` that opens the
    # body, or the end of an @external declaration's line.
    count = 0
    for m in re.finditer(r'\bfn\s*(\w*)\s*\(', text):
        depth, i = 1, m.end()
        while depth and i < len(text):
            depth += {'(': 1, ')': -1}.get(text[i], 0)
            i += 1
        params = text[m.end():i - 1]
        rest = re.match(r'\s*(->\s*[^{\n]+)?', text[i:])
        if not m.group(1) and not is_lambda(text[i:]):
            continue  # a function type inside an annotation, already counted
        # A parameter is annotated when it has a top-level `name: Type`.
        count += len(re.findall(r'(?:^|,)\s*(?:\w+\s+)?\w+\s*:', top_level(params)))
        if rest and rest.group(1):
            count += 1
    return count


def is_lambda(after_params):
    """An anonymous `fn(...)` is a lambda when a body follows it: an optional
    `-> Type` with balanced parentheses, then `{` on the same line. A function
    type is followed by `,`, `)` or the end of the line instead."""
    m = re.match(r'[ \t]*(->[^\n{]*)?\{', after_params)
    if not m:
        return False
    ret = m.group(1) or ''
    return ret.count('(') == ret.count(')')


def top_level(params):
    """The parameter list with nested parentheses blanked, so `fn(a) -> b`
    inside a parameter's type adds no parameter of its own."""
    out, depth = [], 0
    params = params.replace('->', '~~')  # the arrow's `>` closes no `<`
    for ch in params:
        if ch in '(<':
            depth += 1
        elif ch in ')>':
            depth -= 1
        elif depth == 0:
            out.append(ch)
            continue
        out.append(' ')
    return ''.join(out)


def quill_annotations(lines):
    count, in_service = 0, False
    for line in lines:
        s = line.strip()
        if re.match(r'(pub\s+)?service\s+\w+\s*:\s*\{', s):
            in_service = True
            continue
        if in_service and s.startswith('}'):
            in_service = False
            continue
        sig = None
        if in_service:
            m = re.match(r'\w+\s*:\s*(.*)', s)
            sig = m and m.group(1)
        else:
            m = re.match(r'(?:pub\s+)?(?:assume\s+)?\w+\s+:\s+(.*)', s)
            sig = m and m.group(1)
            if not sig:
                # A foreign member, `name : type as "js"`, inside an import block.
                m = re.match(r'(?:assume\s+)?\w+\s*:\s*(.*\bas\s+".*)', s)
                sig = m and m.group(1)
        if not sig:
            continue
        count += quill_signature(sig)
    return count


def quill_signature(sig):
    """Each parameter type, named or not, and the return type; or 1 for a
    value's type."""
    if sig.startswith('('):
        depth, i = 1, 1
        while depth and i < len(sig):
            depth += {'(': 1, ')': -1}.get(sig[i], 0)
            i += 1
        if re.match(r'\s*->', sig[i:]):
            params = [p for p in top_level(sig[1:i - 1]).split(',') if p.strip()]
            return len(params) + 1
    if '~~' in top_level(sig):
        return 2  # one parameter without parentheses, and the return
    return 1


def count(path):
    text = open(path).read()
    if path.endswith('.gleam'):
        lines = code_lines(text, '//')
        return len(lines), words(lines), gleam_annotations(strip_comments(text, '//'))
    lines = code_lines(text, '--')
    return len(lines), words(lines), quill_annotations(lines)


def words(lines):
    return sum(len(l.split()) for l in lines)


def strip_comments(text, comment):
    return '\n'.join(l for l in text.splitlines() if not l.strip().startswith(comment))


if __name__ == '__main__':
    totals = [0, 0, 0]
    print(f'{"lines":>5} {"words":>5} {"ann.":>5}')
    for path in sys.argv[1:]:
        row = count(path)
        totals = [t + n for t, n in zip(totals, row)]
        print(f'{row[0]:5} {row[1]:5} {row[2]:5}  {path}')
    print(f'{totals[0]:5} {totals[1]:5} {totals[2]:5}  total')
