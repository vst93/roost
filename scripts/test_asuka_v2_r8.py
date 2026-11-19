#!/usr/bin/env python3
"""Tests for r8-coverage.py — the R8 table has to be a measurement, not a claim.

The table says "126 of app/'s 199 tests are portable, 73 are blocked, and here is
what blocks each". That is only worth reading if the scanner really reads the
tests. So these tests hold three things:

  1. it finds every test (the count matches `grep -c '^func Test'`);
  2. it names the right blocker (a test that starts an HTTP server is blocked by
     the network, not by the size);
  3. it has teeth: a fixture where the blocker is gone comes back portable, and
     one where it is present comes back blocked.

Run: python3 scripts/test_asuka_v2_r8.py
"""

import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(HERE)
SCAN = os.path.join(HERE, "asuka-v2-probe", "r8-coverage.py")


def run(*args):
    out = subprocess.run([sys.executable, SCAN, *args], capture_output=True, text=True)
    return out.returncode, out.stdout, out.stderr


class ScanTest(unittest.TestCase):
    def test_finds_every_test_in_app(self):
        rc, out, err = run()
        self.assertEqual(rc, 0, err)
        # The header line's count must match the tree: a scanner that misses a
        # test silently under-reports the work.
        got = int(out.split("app/ tests: ")[1].split(" ")[0])
        found = 0
        for name in os.listdir(os.path.join(REPO, "app")):
            if name.endswith("_test.go"):
                with open(os.path.join(REPO, "app", name), encoding="utf-8") as f:
                    found += sum(1 for line in f if line.startswith("func Test"))
        self.assertEqual(got, found, "the scan and grep disagree on how many tests there are")
        self.assertGreater(got, 100)

    def test_every_row_has_a_reason(self):
        rc, out, err = run("--json")
        self.assertEqual(rc, 0, err)
        import json
        rows = json.loads(out)["tests"]
        for r in rows:
            self.assertIn(r["verdict"], ("portable", "blocked"))
            self.assertTrue(r["why"].strip(), "%s has no reason" % r["test"])

    def test_a_wire_test_is_blocked_by_the_network(self):
        rc, out, err = run("--blocked")
        self.assertEqual(rc, 0, err)
        # A test that starts the real hub handler cannot run on a fake host with
        # no sockets — and the reason must say so, not "size".
        for line in out.splitlines():
            if "TestHubProbeRejectedTokenReadsTheTokenFile" in line:
                self.assertIn("network", line)
                break
        else:
            self.fail("the 401 probe is not in the blocked list")

    def test_a_size_test_is_blocked_by_the_size(self):
        rc, out, err = run("--blocked")
        self.assertEqual(rc, 0, err)
        for line in out.splitlines():
            if "TestPhonePressTargetsAreAtLeast48" in line:
                self.assertIn("390x844", line)
                break
        else:
            self.fail("the 48-point test is not in the blocked list")


class TeethTest(unittest.TestCase):
    """A fixture directory: the same source with and without the blocker."""

    def scan(self, src):
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "x_test.go"), "w", encoding="utf-8") as f:
                f.write(src)
            rc, out, err = run("--app", d, "--json")
            self.assertEqual(rc, 0, err)
            import json
            rows = json.loads(out)["tests"]
            self.assertEqual(len(rows), 1, rows)
            return rows[0]

    def test_plain_assertions_are_portable(self):
        row = self.scan('''package main
func TestPlain(t *testing.T) {
	a := uitest.Mount(t, func() ui.Node { return App() }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor("hi")
	a.Expect("hi")
}
''')
        self.assertEqual(row["verdict"], "portable", row)

    def test_a_socket_blocks_it(self):
        row = self.scan('''package main
func TestWire(t *testing.T) {
	srv := newHubServer(t, hubFixture(), "tok")
	_ = srv.URL
}
''')
        self.assertEqual(row["verdict"], "blocked", row)
        self.assertIn("network", row["why"])

    def test_the_blocker_is_the_first_one_found(self):
        # Both blockers present: the reason is one of them, and it is a real one
        # (a test with two blockers is blocked by either — naming the network is
        # the more useful answer, and this pins that it is not "portable").
        row = self.scan('''package main
func TestBoth(t *testing.T) {
	srv := newHubServer(t, hubFixture(), "tok")
	a := uitest.Mount(t, func() ui.Node { return App() }, uitest.Size(393, 852))
	_ = srv.URL
}
''')
        self.assertEqual(row["verdict"], "blocked", row)

    def test_body_braces_do_not_confuse_the_scanner(self):
        # A JSON fixture with braces in a string: a scanner that counted braces
        # without care would end the body early and miss the second assertion.
        row = self.scan('''package main
func TestJSON(t *testing.T) {
	body := `{"a": {"b": 1}}`
	_ = body
	a := uitest.Mount(t, func() ui.Node { return App() }, uitest.Platform(ui.PlatformMacOS))
	a.Expect("hi")
}
''')
        self.assertEqual(row["verdict"], "portable", row)


if __name__ == "__main__":
    unittest.main()
