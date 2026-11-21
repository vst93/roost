#!/usr/bin/env python3
"""icons.py — turn IconPark's own SVG source into `app/icons/icons.asuka`.

Where the markup comes from: `@icon-park/svg` (Apache-2.0, the npm package the
IconPark site is built from). Each icon is one JS file whose body concatenates
an SVG string, with `props.colors[N]` standing in for the theme's palette. This
script reads that package **as it ships**, applies the package's own `outline`
theme (`es/runtime/index.js`'s IconConverter: colors = [currentColor, none,
currentColor, none]), and writes the result as plain SVG — so the app carries
line art at the package's own weight, not a re-drawing of it.

Why generate instead of hand-copying: an icon whose path was retyped is an icon
nobody can re-derive. Re-running this script against a newer package is the
whole update procedure, and `--check` says whether the committed file still
matches (a hand edit shows up as a diff rather than as silent drift).

The two facts this script fixes for the app:
  * **24×24.** IconPark draws on a 48-unit grid; the SVG's own width/height say
    24 and the viewBox stays 48, so a 4-unit stroke lands as 2 points — the
    weight of a 24-point line icon, and `std/svg` scales from there.
  * **currentColor.** Every stroke and every painted fill is currentColor, so
    `svg.View(icon) { color: … }` paints it in the theme's own token. Nothing
    here carries a color of its own, which is what makes one set work in all
    three palettes.

Usage:
  python3 scripts/icons.py --package /tmp/iconpark/package           # write
  python3 scripts/icons.py --package /tmp/iconpark/package --check    # verify
  # getting the package (proxy only on this one command, never exported):
  #   cd /tmp && mkdir -p iconpark && cd iconpark && \\
  #     http_proxy=http://127.0.0.1:7890 https_proxy=http://127.0.0.1:7890 \\
  #     npm pack @icon-park/svg@1.4.2 && tar xf icon-park-svg-1.4.2.tgz
"""
import argparse
import json
import re
import sys
from pathlib import Path

repo = Path(__file__).resolve().parents[1]
out_file = repo / 'app' / 'icons' / 'icons.asuka'

# What the window draws, and the IconPark name behind each one. The Asuka name is
# the app's word for the *meaning*; the comment is the package's own name, so a
# reader can find it on iconpark.oceanengine.com.
ICONS = [
    # name in the app      IconPark name       what it is for
    ('chevronDown',        'down',             'a folded tool row, closed'),
    ('chevronRight',       'right',            'a folded tool row, open'),
    ('send',               'send',             'the composer'),
    ('stop',               'square',           'Stop, while a turn runs'),
    ('refresh',            'refresh',          'read the hub again'),
    ('copy',               'copy',             'copy a tool output'),
    ('check',              'check',            'a saved / answered line'),
    ('close',              'close',            'dismiss'),
    ('settings',           'setting',          'the settings screen'),
    ('terminal',           'terminal',         'a tool result, and the terminal itself'),
    ('pause',              'pause',            'stop following the pane'),
    ('play',               'play',             'follow the pane again'),
    ('folder',             'folder',           'a working directory'),
    ('connection',         'connection',       'the Connection group'),
    ('robot',              'robot',            'the Hermes group: what roostd starts turns on'),
    ('list',               'list',             'the session list'),
    ('search',             'search',           'search'),
    ('more',               'more',             'more actions'),
    ('info',               'info',             'an explanation line'),
    ('time',               'time',             'when a session was last touched'),
    ('server',             'server',           'the hub'),
    ('code',               'code',             'a code block'),
    ('attention',          'attention',        'needs you: blocked on a person'),
    ('back',               'left',             'back to the list'),
    ('add',                'add',              'a new session'),
    ('theme',              'theme',            'the Appearance group'),
    ('language',           'translate',        'the Language group'),
]

# The package's outline theme, from es/runtime/index.js's IconConverter.
OUTLINE_COLORS = ['currentColor', 'none', 'currentColor', 'none']
GRID = 48          # IconPark's own unit
SIZE = 24          # the app's: a 4-unit stroke reads as 2 points
STROKE = 4
CAP = 'round'
JOIN = 'round'


def camel_to_pascal(name):
    return ''.join(part[:1].upper() + part[1:] for part in name.split('-'))


def icon_svg(package, iconpark_name):
    """The icon's SVG, with the package's own outline theme applied."""
    path = package / 'es' / 'icons' / (camel_to_pascal(iconpark_name) + '.js')
    if not path.is_file():
        raise SystemExit('no such icon in the package: %s (%s)' % (iconpark_name, path))
    source = path.read_text()

    # The body is `'…' + '…' + …` of single-quoted strings. The runtime's
    # substitutions are applied to that body first (the props sit *between* the
    # quoted pieces), then the pieces are joined into one markup string.
    body = source.split('return ', 1)
    if len(body) != 2:
        raise SystemExit('%s: not the shape this script reads' % path)
    js = body[1]

    def splice(prop, value):
        """`'…' + props.X + '…'` → `'…value…'`."""
        nonlocal js
        pattern = r"'\s*\+\s*props\." + prop + r"\s*\+\s*'"
        js, n = re.subn(pattern, lambda _m: str(value), js)
        return n

    for prop, value in [('size', SIZE), ('strokeWidth', STROKE),
                        ('strokeLinecap', CAP), ('strokeLinejoin', JOIN)]:
        splice(prop, value)
    js, n = re.subn(r"'\s*\+\s*props\.colors\[(\d)\]\s*\+\s*'",
                    lambda m: OUTLINE_COLORS[int(m.group(1))], js)
    if n == 0:
        raise SystemExit('%s: no palette slot — is this an outline icon?' % path)

    pieces = re.findall(r"'((?:[^'\\]|\\.)*)'", js)
    if not pieces:
        raise SystemExit('%s: no markup found' % path)
    markup = ''.join(pieces)

    leftover = re.search(r"props\.\w+", markup)
    if leftover:
        raise SystemExit('%s: %s is not a prop this script knows' % (path, leftover.group(0)))
    # An icon is one <svg>; anything before it is the XML declaration, which
    # std/svg does not need and the compiler should not carry.
    markup = markup[markup.index('<svg'):]
    if 'viewBox="0 0 %d %d"' % (GRID, GRID) not in markup:
        raise SystemExit('%s: not on IconPark\'s %d-unit grid' % (path, GRID))
    return markup


def header(package):
    version = json.loads((package / 'package.json').read_text())
    return '''// The window's icons, generated — do not edit by hand.
//
// Source: IconPark (iconpark.oceanengine.com), %s %s, Apache-2.0.
// Regenerate: python3 scripts/icons.py --package /path/to/unpacked/@icon-park/svg
//
// Every glyph is IconPark's own markup under the package's `outline` theme, so
// the whole set is one linear style on a 24-point grid with a 2-point stroke.
// `currentColor` is the only color in here: app/icons/controls.asuka paints it
// with a theme token, which is how the same set is legible in black, white and
// gray without a second copy. A glyph that needed a color of its own would be a
// glyph that breaks one of the three.

import std/svg

''' % (version.get('name', '@icon-park/svg'), version.get('version', '?'))


def render(package):
    lines = [header(package)]
    for app_name, iconpark_name, why in ICONS:
        markup = icon_svg(package, iconpark_name)
        if '"""' in markup:
            raise SystemExit('%s: markup holds a triple quote' % iconpark_name)
        lines.append('/// %s — IconPark `%s`.' % (why[:1].upper() + why[1:], iconpark_name))
        lines.append('pub let %s = svg.Icon(r"""%s""")' % (app_name, markup))
        lines.append('')
    return '\n'.join(lines)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--package', required=True,
                        help='an unpacked @icon-park/svg package (holds es/icons/*.js)')
    parser.add_argument('--check', action='store_true',
                        help='exit 1 if the committed file is not what this would write')
    parser.add_argument('--out', default=str(out_file))
    args = parser.parse_args()

    package = Path(args.package)
    if not (package / 'es' / 'icons').is_dir():
        raise SystemExit('%s has no es/icons: unpack the package first' % package)

    text = render(package)
    target = Path(args.out)
    if args.check:
        if not target.is_file():
            print('ICONS=FAIL %s does not exist' % target)
            return 1
        if target.read_text() != text:
            print('ICONS=FAIL %s is not what the package renders' % target)
            return 1
        print('ICONS=PASS %s matches @icon-park/svg (%d glyphs)' % (target, len(ICONS)))
        return 0
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_text(text)
    print('wrote %s (%d glyphs)' % (target, len(ICONS)))
    return 0


if __name__ == '__main__':
    sys.exit(main())
