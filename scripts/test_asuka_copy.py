#!/usr/bin/env python3
"""Fixtures for the copy gate: every rule has to be able to fail.

Each test feeds the gate a small app and asserts the *intended* problem is
reported — and, for the passes, that nothing is. A gate that cannot go red is a
gate that will not notice a hardcoded word.
"""
import importlib.util
import json
import sys
import unittest
from pathlib import Path

repo = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('copygate', repo / 'scripts/smoke/asuka-copy.py')
gate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(gate)


def catalogs(en, zh):
    return {'en': dict({'@@locale': 'en'}, **en), 'zh': dict({'@@locale': 'zh'}, **zh)}


class Catalogs(unittest.TestCase):
    def test_identical_key_sets_pass(self):
        self.assertEqual(gate.check_catalogs(catalogs({'a': 'One'}, {'a': '一'})), [])

    def test_a_missing_key_is_reported(self):
        problems = gate.check_catalogs(catalogs({'a': 'One', 'b': 'Two'}, {'a': '一'}))
        self.assertTrue(any("'b'" in p and 'zh.json is missing' in p for p in problems), problems)

    def test_a_placeholder_dropped_in_translation_is_reported(self):
        problems = gate.check_catalogs(catalogs({'a': 'Saved to {file}'}, {'a': '已保存'}))
        self.assertTrue(any('{file}' in p for p in problems), problems)

    def test_a_translated_to_english_chinese_column_is_reported(self):
        # This is the case `asuka i18n check` passes and the round is about.
        problems = gate.check_catalogs(catalogs({'a': 'Sessions'}, {'a': 'Sessions'}))
        self.assertTrue(any('no Chinese' in p for p in problems), problems)

    def test_a_message_of_placeholders_alone_needs_no_translation(self):
        self.assertEqual(gate.check_catalogs(
            catalogs({'a': '{role} · {type}'}, {'a': '{role} · {type}'})), [])

    def test_a_message_of_product_nouns_needs_no_translation(self):
        self.assertEqual(gate.check_catalogs(
            catalogs({'a': 'Hub token'}, {'a': 'Hub token'})), [])

    def test_the_language_picker_names_itself_in_its_own_language(self):
        self.assertEqual(gate.check_catalogs(
            catalogs({'languageEnglish': 'English', 'languageChinese': '简体中文'},
                     {'languageEnglish': 'English', 'languageChinese': '简体中文'})), [])


class Source(unittest.TestCase):
    def check(self, source):
        # The gate's own filter, so a fixture cannot pass by testing a step the
        # gate does not use.
        return [(n, t) for n, t in gate.drawn_literals(gate.strip_tests(source))
                if gate.is_copy(t)]

    def test_a_tr_call_is_not_a_literal(self):
        self.assertEqual(self.check('Text(tr.heading()) { }'), [])

    def test_a_hardcoded_word_in_text_is_found(self):
        found = self.check('Text("Sessions") { }')
        self.assertEqual(found, [(1, 'Sessions')])

    def test_a_hardcoded_word_in_a_button_is_found(self):
        self.assertEqual(self.check('Button("Send") { }'), [(1, 'Send')])

    def test_a_hardcoded_placeholder_is_found(self):
        self.assertEqual(self.check('TextField { placeholder: "Type here" }'),
                         [(1, 'Type here')])

    def test_a_glyph_or_a_number_is_not_copy(self):
        for line in ('Text("▸") { }', 'Text("—") { }', 'Text("{n}") { }',
                     'Text("roost") { }', 'Text("https://hub.example.com") { }'):
            self.assertEqual(self.check(line), [], line)

    def test_a_font_family_inside_a_text_is_not_the_text(self):
        self.assertEqual(self.check('Text(body) { font: Font(family: "DejaVu Sans Mono") }'), [])

    def test_a_command_is_not_copy(self):
        self.assertEqual(self.check('Text("roostd serve --agent hermes") { }'), [])

    def test_a_test_block_is_a_fixture_not_copy(self):
        source = 'test "x" {\n  let app = mount(H)\n  app.expect("Sessions")\n}\n'
        self.assertEqual(self.check(source), [])

    def test_the_opt_out_is_per_line(self):
        self.assertEqual(self.check('Text("readout") { } // copy-gate: fixture'), [])
        self.assertEqual(self.check('Text("readout") { }'), [(1, 'readout')])


class Keys(unittest.TestCase):
    def test_a_key_that_is_not_in_the_catalog_is_reported(self):
        path = repo / 'app/locales/en.json'
        cats = {'en': json.loads(path.read_text())}
        tmp = repo / 'scripts/_copygate_fixture.asuka'
        try:
            tmp.write_text('Text(tr.noSuchKeyInTheCatalog()) { }\n')
            problems = gate.check_keys([tmp], cats)
            self.assertTrue(any('noSuchKeyInTheCatalog' in p for p in problems), problems)
        finally:
            tmp.unlink(missing_ok=True)

    def test_the_apps_own_keys_all_exist(self):
        cats = gate.catalogs()
        self.assertEqual(gate.check_keys(gate.sources(), cats), [])


if __name__ == '__main__':
    unittest.main(verbosity=2)
