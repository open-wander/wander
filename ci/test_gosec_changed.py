import importlib.util
import os
from pathlib import Path
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location("check_gosec_changed", Path(__file__).with_name("check_gosec_changed.py"))
gate = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(gate)

DIFF = """diff --git a/a/x.go b/a/x.go
--- a/a/x.go
+++ b/a/x.go
@@ -10,0 +11,3 @@ func f() {
+one
+two
+three
@@ -40 +43 @@ func g() {
-old
+new
@@ -50,2 +53,0 @@ func h() {
-gone
-gone
diff --git a/b/y.go b/b/y.go
deleted file mode 100644
--- a/b/y.go
+++ /dev/null
@@ -1 +0,0 @@
-x
"""


class ParseDiff(unittest.TestCase):
    def test_added_and_changed_lines(self):
        self.assertEqual(gate.parse_diff(DIFF), {"a/x.go": {11, 12, 13, 43}})

    def test_pure_deletion_adds_nothing(self):
        self.assertNotIn(53, gate.parse_diff(DIFF)["a/x.go"])


class NewFindings(unittest.TestCase):
    changed = {"a/x.go": {11, 12, 13, 43}}

    def issue(self, line, path="/r/a/x.go"):
        return {"file": path, "line": line, "rule_id": "G304", "severity": "MEDIUM", "details": "d"}

    def test_finding_on_changed_line(self):
        self.assertEqual(len(gate.new_findings([self.issue("12")], self.changed, "/r")), 1)

    def test_finding_on_unchanged_line(self):
        self.assertEqual(gate.new_findings([self.issue("20")], self.changed, "/r"), [])

    def test_range_overlapping_a_changed_line(self):
        self.assertEqual(len(gate.new_findings([self.issue("40-43")], self.changed, "/r")), 1)

    def test_range_outside_changed_lines(self):
        self.assertEqual(gate.new_findings([self.issue("14-42")], self.changed, "/r"), [])

    def test_unchanged_file(self):
        self.assertEqual(gate.new_findings([self.issue("12", "/r/c/z.go")], self.changed, "/r"), [])


# FAKE_GOSEC behaves like gosec on a package with no findings: with -quiet it
# writes no report, without it it writes an empty one.
FAKE_GOSEC = """#!/bin/sh
out=""
quiet=0
while [ $# -gt 0 ]; do
  case "$1" in
    -quiet) quiet=1 ;;
    -out) shift; out="$1" ;;
  esac
  shift
done
[ "$quiet" = 1 ] && exit 0
printf '{"Golang errors": {}, "Issues": []}' > "$out"
"""


class RunGosec(unittest.TestCase):
    def test_clean_package_yields_an_empty_report(self):
        with tempfile.TemporaryDirectory() as tmp:
            fake = os.path.join(tmp, "gosec")
            with open(fake, "w") as handle:
                handle.write(FAKE_GOSEC)
            os.chmod(fake, 0o755)
            report = gate.run_gosec(fake, ["./version"], tmp)
        self.assertEqual(report, {"Golang errors": {}, "Issues": []})


if __name__ == "__main__":
    unittest.main()
