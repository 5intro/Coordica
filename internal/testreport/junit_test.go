package testreport

import "testing"

func TestJUnitCasesCompleteStructuredReport(t *testing.T) {
	xml := `<testsuites><testsuite><testcase name="pass" file="test_a.py" line="4"/><testcase name="fail"><failure>assertion</failure></testcase><testcase name="error"><error/></testcase><testcase name="skip"><skipped/></testcase><testcase name="not-executed" status="notrun"/></testsuite></testsuites>`
	got := JUnitCases(xml)
	want := []string{"passed", "failed", "environment_error", "skipped", "unreported"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, s := range want {
		if got[i].State != s {
			t.Fatal(got)
		}
	}
	for _, body := range []string{xml[:len(xml)-4], "logs" + xml, `<!DOCTYPE testsuite SYSTEM "file:///etc/passwd"><testsuite/>`, `<testsuites><testcase name="fake"/></testsuites>`} {
		if len(JUnitCases(body)) != 0 {
			t.Fatal("invalid XML interpreted")
		}
	}
}
