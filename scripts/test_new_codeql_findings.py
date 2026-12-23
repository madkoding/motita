"""python3 scripts/test_new_codeql_findings.py"""
import importlib.util
import pathlib
import unittest

path = pathlib.Path(__file__).with_name("new-codeql-findings.py")
spec = importlib.util.spec_from_file_location("findings", path)
findings = importlib.util.module_from_spec(spec)
spec.loader.exec_module(findings)

DIFF = """\
diff --git a.go a.go
--- a.go
+++ a.go
@@ -3 +3,2 @@ func a() {
-old
+new
+++ b.go
@@ -20,2 +20,0 @@ func b() {
-a check
-that is gone
diff --git gone.go gone.go
--- gone.go
+++ /dev/null
@@ -1 +0,0 @@
-package gone
"""


def finding(*where):
    at = [{"physicalLocation": {"artifactLocation": {"uri": f}, "region": {"startLine": n}}} for f, n in where]
    return {"ruleId": "r", "message": {"text": "m"}, "locations": at[:1], "relatedLocations": at[1:]}


class Test(unittest.TestCase):
    changed = findings.changed_lines(DIFF)

    def test_the_changed_lines_are_read_from_the_diff(self):
        self.assertEqual(self.changed, {"a.go": {3, 4, 20, 21}, "/dev/null": {0, 1}})

    def test_a_name_that_cannot_be_compared_is_an_error(self):
        with self.assertRaises(ValueError):
            findings.changed_lines('+++ "a\\tb.go"\n@@ -0,0 +1 @@\n+x\n')

    def test_a_finding_on_or_related_to_a_changed_line_is_new(self):
        for where in ([("a.go", 3)], [("a.go", 4)], [("a.go", 21)], [("old.go", 9), ("a.go", 4)]):
            self.assertTrue(findings.is_new(finding(*where), self.changed), where)

    def test_a_finding_elsewhere_is_not(self):
        for where in ([("a.go", 5)], [("b.go", 3)], [("old.go", 9), ("a.go", 2)]):
            self.assertFalse(findings.is_new(finding(*where), self.changed), where)

    def test_a_finding_without_a_place_is_new(self):
        self.assertTrue(findings.is_new({"message": {}}, self.changed))
        self.assertTrue(findings.is_new(finding(("a.go", None)), self.changed))

    def test_a_finding_that_spans_a_changed_line_is_new(self):
        wide = finding(("a.go", 1))
        wide["locations"][0]["physicalLocation"]["region"]["endLine"] = 3
        self.assertTrue(findings.is_new(wide, self.changed))


if __name__ == "__main__":
    unittest.main()
