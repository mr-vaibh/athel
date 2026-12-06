package gates

import (
	"reflect"
	"strings"
	"testing"
)

// The readers turn other languages' reports into the same per-test results and coverage
// profile Go's gates use (M5.5-plan task 4), so the unit and coverage gates judge every language
// alike.

const nodeJUnit = `<?xml version="1.0" encoding="utf-8"?>
<testsuites>
	<testsuite name="phone" tests="3" failures="1" skipped="1">
		<testcase name="accepts E.164" classname="test" file="/w/repo/test/phone.test.ts"/>
		<testcase name="rejects letters" classname="test" file="/w/repo/test/phone.test.ts">
			<failure type="testCodeFailure" message="expected false">AssertionError</failure>
		</testcase>
		<testsuite name="edge cases">
			<testcase name="empty" classname="test" file="/w/repo/test/phone.test.ts"><skipped type="skipped"/></testcase>
		</testsuite>
	</testsuite>
	<testcase name="top level" classname="test" file="/w/repo/test/util.test.ts"/>
</testsuites>`

const pytestJUnit = `<?xml version="1.0" encoding="utf-8"?><testsuites><testsuite name="pytest" errors="1" failures="0" skipped="0" tests="3">
<testcase classname="tests.test_points" name="test_add" time="0.001"/>
<testcase classname="tests.test_points.TestRedeem" name="test_negative" time="0.001"><error message="fixture missing">E</error></testcase>
<testcase classname="" name="tests.test_broken" time="0"><error message="collection failure">ImportError</error></testcase>
</testsuite></testsuites>`

const vitestJUnit = `<?xml version="1.0" encoding="UTF-8" ?>
<testsuites name="vitest tests" tests="2" failures="0" errors="0">
    <testsuite name="src/order.test.ts" timestamp="2026-12-06T10:00:00" tests="2" failures="0" errors="0" skipped="0">
        <testcase classname="src/order.test.ts" name="order &gt; totals" time="0.002"></testcase>
        <testcase classname="src/order.test.ts" name="order &gt; empty cart" time="0.001"></testcase>
    </testsuite>
    <testsuite name="src/broken.test.ts" tests="0" failures="0" errors="1" skipped="0"></testsuite>
</testsuites>`

func TestParseJUnit(t *testing.T) {
	tests := []struct {
		name   string
		xml    string
		want   map[string]string
		broken []string
	}{
		{"node --test, nested suites and a top-level test", nodeJUnit, map[string]string{
			"test/phone.test.ts phone/accepts E.164":    Pass,
			"test/phone.test.ts phone/rejects letters":  Fail,
			"test/phone.test.ts phone/edge cases/empty": Skip,
			"test/util.test.ts top level":               Pass,
		}, nil},
		{"pytest, an error and a module that does not collect", pytestJUnit, map[string]string{
			"tests.test_points test_add":                 Pass,
			"tests.test_points.TestRedeem test_negative": Fail,
			" tests.test_broken":                         Fail,
		}, nil},
		{"vitest, a file that fails to load", vitestJUnit, map[string]string{
			"src/order.test.ts order > totals":     Pass,
			"src/order.test.ts order > empty cart": Pass,
		}, []string{"src/broken.test.ts"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := ParseJUnit(tt.xml, "/w/repo")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(r.Tests, tt.want) || !reflect.DeepEqual(r.BrokenPackages, tt.broken) {
				t.Errorf("tests %v broken %v\nwant %v broken %v", r.Tests, r.BrokenPackages, tt.want, tt.broken)
			}
		})
	}
	if _, err := ParseJUnit("not xml <", "/w"); err == nil {
		t.Error("an unreadable report is an error, never a green run")
	}
	if _, err := ParseJUnit(`<?xml version="1.0"?><other/>`, "/w"); err == nil {
		t.Error("a document that is not JUnit is an error")
	}
}

const jestJSON = `{"numFailedTests":1,"testResults":[
 {"name":"/w/repo/src/cart.test.ts","status":"failed","message":"","assertionResults":[
  {"ancestorTitles":["cart","totals"],"title":"adds tax","status":"passed"},
  {"ancestorTitles":["cart"],"title":"rounds","status":"failed"},
  {"ancestorTitles":[],"title":"later","status":"todo"},
  {"ancestorTitles":[],"title":"off","status":"pending"}]},
 {"name":"/w/repo/src/broken.test.ts","status":"failed","message":"Cannot find module './x'","assertionResults":[]},
 {"name":"/elsewhere/x.test.ts","status":"passed","assertionResults":[{"ancestorTitles":[],"title":"ok","status":"passed"}]}]}`

func TestParseJestJSON(t *testing.T) {
	r, err := ParseJestJSON("> jest --json\n"+jestJSON, "/w/repo")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"src/cart.test.ts cart/totals/adds tax": Pass,
		"src/cart.test.ts cart/rounds":          Fail,
		"src/cart.test.ts later":                Skip,
		"src/cart.test.ts off":                  Skip,
		"/elsewhere/x.test.ts ok":               Pass,
	}
	if !reflect.DeepEqual(r.Tests, want) || !reflect.DeepEqual(r.BrokenPackages, []string{"src/broken.test.ts"}) {
		t.Errorf("tests %v broken %v", r.Tests, r.BrokenPackages)
	}
	for _, bad := range []string{"no json here", `{"testResults": 3}`, `{"other": 1}`} {
		if _, err := ParseJestJSON(bad, "/w"); err == nil {
			t.Errorf("%q must be an error", bad)
		}
	}
}

const lcovReport = `TN:
SF:/w/repo/src/cart.ts
FN:1,total
FNDA:3,total
DA:1,3
DA:2,3
DA:4,0
DA:5,0,abc123
LF:4
LH:2
end_of_record
SF:src/tax.ts
DA:1,1
end_of_record
`

func TestParseLCOV(t *testing.T) {
	p, err := ParseLCOV(lcovReport, "/w/repo")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Total(); got < 59.9 || got > 60.1 {
		t.Errorf("total %v, want 60 (3 of 5 lines)", got)
	}
	covered, uncovered := p.ChangedCoverage(map[string][]int{"src/cart.ts": {1, 3, 4}, "src/tax.ts": {1}})
	if covered != 2 || uncovered != 1 {
		t.Errorf("changed lines %d covered, %d not; want 2 and 1 (line 3 has no code)", covered, uncovered)
	}
	for _, bad := range []string{"DA:1,1\n", "SF:a.ts\nDA:x,1\n", "SF:a.ts\nDA:1\n"} {
		if _, err := ParseLCOV(bad, "/w"); err == nil || !strings.Contains(err.Error(), "lcov") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if p, err := ParseLCOV("", "/w"); err != nil || len(p.Blocks) != 0 {
		t.Errorf("an empty report: %+v %v", p, err)
	}
}

func TestESLintLines(t *testing.T) {
	out := `> eslint
[{"filePath":"/w/repo/src/a.ts","messages":[{"ruleId":"no-unused-vars","line":3,"column":7,"message":"'x' is unused."},
 {"ruleId":"complexity","line":10,"column":1,"message":"Function 'f' has a complexity of 17."},{"ruleId":null,"line":1,"column":1,"message":"Parsing error"}]},
 {"filePath":"/w/repo/src/b.ts","messages":[]}]`
	all, err := ESLintLines(out, "/w/repo")
	want := []string{"src/a.ts:3:7: no-unused-vars 'x' is unused.", "src/a.ts:10:1: complexity Function 'f' has a complexity of 17.", "src/a.ts:1:1: parse Parsing error"}
	if err != nil || !reflect.DeepEqual(all, want) {
		t.Errorf("%q %v", all, err)
	}
	if only, _ := ESLintLines(out, "/w/repo", "complexity", "max-lines-per-function"); len(only) != 1 || !strings.Contains(only[0], "complexity of 17") {
		t.Errorf("only the named rules: %q", only)
	}
	if got := NewLines("", strings.Join(all, "\n")); len(got) != 3 {
		t.Errorf("the lines are NewLines' shape: %q", got)
	}
	for _, bad := range []string{"no json", "[{\"filePath\": 3}]"} {
		if _, err := ESLintLines(bad, "/w"); err == nil {
			t.Errorf("%q must be an error", bad)
		}
	}
}
