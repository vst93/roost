#!/usr/bin/env python3
"""The copy gate (docs/ASUKA-V2.md R8): every word on screen is in the catalog.

Three checks, none of which the Asuka compiler performs:

  1. the catalogs — en.json and zh.json carry the same keys, every key's
     placeholders are the same on both sides, and the Chinese column is really
     Chinese (`asuka i18n check` passes a zh.json translated back to English, so
     it cannot be the gate for "this app speaks two languages");

  2. the source — a literal handed to a drawn position (`Text(...)`,
     `Button(...)`, `Segmented([...])`, `placeholder:`, `title:`) is a `tr.*`
     call or something with no words in it (a glyph, a number, a URL, a shell
     command, a font family). A hardcoded "Send" fails here; the compiler says
     nothing about it;

  3. the keys — every `tr.key` a file says exists in both catalogs.

Test blocks are not scanned (their literals are fixtures, not copy), and a line
can say `// copy-gate: fixture` to opt out — each such line is a claim that the
string is a fixture, and the claim is visible in review.

Run with no arguments for the gate; scripts/test_asuka_copy.py drives the
fixtures that prove each rule has teeth.
"""
import json
import re
import sys
from pathlib import Path

repo = Path(__file__).resolve().parents[2]
appdir = repo / 'app'

# Words that are not copy: the product's name, and the protocol's own noun for
# the thing a person connects to. A new entry is a decision that this word is not
# translated — which is why "Hub" is here and "Sessions" is not.
BRAND = {'roost', 'Hub'}
# The same for the Chinese column: a message made only of these words has
# nothing to translate ("Hub token" stays "Hub token").
TERMS = BRAND | {'token'}

# The drawn positions: the calls whose first argument is on screen, and the
# fields whose value is.
CALLS = re.compile(r'\b(Text|Button|Segmented|TextField|Selectable)\s*\(')
FIELDS = re.compile(r'\b(placeholder|title)\s*:\s*')
STRING = re.compile(r'"((?:[^"\\]|\\.)*)"')
PLACEHOLDER = re.compile(r'\{[^}]*\}')
WORD = re.compile(r'[A-Za-z\u00c0-\u024f\u0370-\u03ff\u0400-\u04ff'
                  r'\u3040-\u30ff\u3400-\u4dbf\u4e00-\u9fff\uac00-\ud7af]')
CJK = re.compile(r'[\u4e00-\u9fff]')
OPT_OUT = 'copy-gate: fixture'


def catalogs():
    out = {}
    for tag in ('en', 'zh'):
        path = appdir / 'locales' / (tag + '.json')
        if not path.exists():
            raise SystemExit('missing catalog: ' + str(path))
        out[tag] = json.loads(path.read_text())
    return out


def check_catalogs(cats):
    problems = []
    en, zh = cats['en'], cats['zh']
    keys_en = {k for k in en if not k.startswith('@@')}
    keys_zh = {k for k in zh if not k.startswith('@@')}
    for key in sorted(keys_en - keys_zh):
        problems.append('zh.json is missing the key {0!r}'.format(key))
    for key in sorted(keys_zh - keys_en):
        problems.append('en.json is missing the key {0!r}'.format(key))
    # The two segment words of the language picker name their language in
    # itself: "English" is English on a Chinese screen, on purpose.
    untranslated = {'languageEnglish', 'languageChinese'}
    for key in sorted(keys_en & keys_zh):
        want = set(PLACEHOLDER.findall(en[key]))
        got = set(PLACEHOLDER.findall(zh[key]))
        if want != got:
            problems.append('{0!r}: en has {1}, zh has {2}'.format(
                key, sorted(want), sorted(got)))
        if not str(zh[key]).strip():
            problems.append('{0!r}: the zh message is empty'.format(key))
        if key in untranslated:
            continue
        # A message that is only placeholders and punctuation ("{role} · {type}")
        # has nothing to translate; everything else has to have Chinese in it.
        words = set(re.findall(r'[A-Za-z]+', PLACEHOLDER.sub('', str(en[key]))))
        if words - TERMS and not CJK.search(str(zh[key])):
            problems.append('{0!r}: zh.json has no Chinese in it ({1!r})'.format(
                key, zh[key]))
    return problems


def strip_tests(source):
    """The source with every `test "…" { … }` block blanked out, line numbers kept."""
    lines = source.splitlines()
    out = list(lines)
    i = 0
    while i < len(lines):
        if re.match(r'^\s*test\s+"', lines[i]):
            depth = 0
            started = False
            while i < len(lines):
                depth += lines[i].count('{') - lines[i].count('}')
                started = started or '{' in lines[i]
                out[i] = ''
                i += 1
                if started and depth <= 0:
                    break
        else:
            i += 1
    return '\n'.join(out)


def drawn_literals(source):
    """Every string literal in a drawn position, with its line number.

    A call's own argument list is scanned up to its balanced `)`; a nested call's
    literals belong to that call (so `Text(text) { font: Font(family: "X") }`
    yields nothing, and `Text(if a { "▸" } else { "▾" })` yields both).
    """
    found = []
    for number, line in enumerate(source.splitlines(), 1):
        code = line.split('//', 1)[0]
        if OPT_OUT in line:
            continue
        for match in CALLS.finditer(code):
            rest = code[match.end():]
            depth = 1
            segment = ''
            for ch in rest:
                if ch == '(':
                    depth += 1
                elif ch == ')':
                    depth -= 1
                    if depth == 0:
                        break
                if depth == 1:
                    segment += ch
            for literal in STRING.finditer(segment):
                found.append((number, literal.group(1)))
        for match in FIELDS.finditer(code):
            literal = STRING.match(code, match.end())
            if literal:
                found.append((number, literal.group(1)))
    return found


def is_copy(text):
    bare = PLACEHOLDER.sub('', text).strip()
    if not bare or bare in BRAND:
        return False
    if bare.startswith('http://') or bare.startswith('https://'):
        return False
    # A font family is a name a person never reads.
    if re.match(r'^[A-Z][A-Za-z]*( [A-Z][A-Za-z]*)+$', bare) and bare not in BRAND:
        return False
    # A command a person copies and runs: a program's name, then something.
    first = bare.split()[0]
    if re.match(r'^[a-z][a-z0-9_-]*$', first) and (len(bare.split()) > 1 or '/' in bare):
        return False
    return bool(WORD.search(bare))


def check_source(files):
    problems = []
    for path in files:
        for number, text in drawn_literals(strip_tests(path.read_text())):
            if is_copy(text):
                problems.append('{0}:{1}: a hardcoded word on screen: {2!r}'.format(
                    path.relative_to(repo), number, text))
    return problems


def check_keys(files, cats):
    problems = []
    keys = {k for k in cats['en'] if not k.startswith('@@')}
    for path in files:
        for number, line in enumerate(path.read_text().splitlines(), 1):
            for key in re.findall(r'\btr\.([A-Za-z_][A-Za-z0-9_]*)\s*\(', line):
                if key not in keys:
                    problems.append('{0}:{1}: tr.{2} is not in the catalogs'.format(
                        path.relative_to(repo), number, key))
    return problems


def sources():
    return sorted(p for p in appdir.rglob('*.asuka') if 'dist' not in p.parts)


def main(argv):
    files = sources()
    cats = catalogs()
    problems = check_catalogs(cats) + check_source(files) + check_keys(files, cats)
    keys = len([k for k in cats['en'] if not k.startswith('@@')])
    for problem in problems:
        print('FAIL ' + problem)
    print('COPY={0}  {1} messages in {2}  {3} files scanned  {4} problem(s)'.format(
        'FAIL' if problems else 'PASS', keys,
        '/'.join(sorted(cats)), len(files), len(problems)))
    return 1 if problems else 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
