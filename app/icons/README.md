# app/icons — the window's icon set

**IconPark** (iconpark.oceanengine.com), Apache-2.0, from `@icon-park/svg` 1.4.2.

- `icons.asuka` is **generated** — do not edit it. Regenerate with
  `python3 scripts/icons.py --package /path/to/unpacked/@icon-park/svg`.
  `--check` exits 1 if the committed file is not what the package renders.
- `controls.asuka` is hand-written: `Glyph`, `GlyphLabel`, `IconButton`.

## The three rules the set holds

1. **One linear style, 24×24.** IconPark draws on a 48-unit grid; the generated
   SVG says `width/height=24` and keeps `viewBox="0 0 48 48"`, so a 4-unit stroke
   lands as 2 points.
2. **`currentColor` only.** No glyph carries a color of its own, so `Glyph`'s
   `tint` is the only thing that paints it — one set, three themes.
3. **A glyph never stands alone without a name.** `IconButton` requires a
   `label` (screen readers and the pointer's tooltip); `GlyphLabel` keeps the
   word beside the glyph and hides the glyph from screen readers.

## Getting the package

```sh
cd /tmp && mkdir -p iconpark && cd iconpark
http_proxy=http://127.0.0.1:7890 https_proxy=http://127.0.0.1:7890 \
  npm pack @icon-park/svg@1.4.2 && tar xf icon-park-svg-1.4.2.tgz
python3 /path/to/roost/scripts/icons.py --package /tmp/iconpark/package --check
```

The proxy is on those two commands only — never exported (D0 rule 2).
