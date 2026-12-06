package gates

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Readers for the report formats other languages' tools write (M5.5-plan task 4): JUnit XML
// (node --test, Vitest, pytest, and most JVM and .NET runners), Jest's --json, and lcov (Jest,
// node --test, Vitest, pytest-cov). They give the same TestRun and Profile Go's gates use, so
// every language is judged by the same comparison with the baseline. Test IDs only need to be
// stable between the baseline and later runs; paths are made relative to the worktree.

type junitCase struct {
	Name      string    `xml:"name,attr"`
	Classname string    `xml:"classname,attr"`
	File      string    `xml:"file,attr"`
	Failure   *struct{} `xml:"failure"`
	Error     *struct{} `xml:"error"`
	Skipped   *struct{} `xml:"skipped"`
}

type junitSuite struct {
	XMLName xml.Name
	Name    string       `xml:"name,attr"`
	Errors  int          `xml:"errors,attr"`
	Suites  []junitSuite `xml:"testsuite"`
	Cases   []junitCase  `xml:"testcase"`
}

// ParseJUnit reads a JUnit XML report. A test is "file-or-class name", where node --test's
// reporter, which gives each test its file, also names the describe blocks around it. A suite
// that reports errors but holds no test is a file that failed to load: a broken package.
func ParseJUnit(report, root string) (TestRun, error) {
	r := TestRun{Tests: map[string]string{}}
	var doc junitSuite
	if err := xml.Unmarshal([]byte(report), &doc); err != nil {
		return r, errors.New("unreadable JUnit report: " + err.Error())
	}
	if doc.XMLName.Local != "testsuites" && doc.XMLName.Local != "testsuite" {
		return r, errors.New("not a JUnit report: the root element is <" + doc.XMLName.Local + ">")
	}
	walkJUnit(doc, nil, root, &r)
	sort.Strings(r.BrokenPackages)
	return r, nil
}

func walkJUnit(s junitSuite, path []string, root string, r *TestRun) {
	if s.XMLName.Local == "testsuite" && s.Errors > 0 && countCases(s) == 0 {
		r.BrokenPackages = append(r.BrokenPackages, relTo(root, s.Name))
	}
	for _, c := range s.Cases {
		id := c.Classname + " " + c.Name
		if c.File != "" {
			id = relTo(root, c.File) + " " + strings.Join(append(append([]string{}, path...), c.Name), "/")
		}
		switch {
		case c.Failure != nil || c.Error != nil:
			r.Tests[id] = Fail
		case c.Skipped != nil:
			r.Tests[id] = Skip
		default:
			r.Tests[id] = Pass
		}
	}
	for _, sub := range s.Suites {
		walkJUnit(sub, append(append([]string{}, path...), sub.Name), root, r)
	}
}

func countCases(s junitSuite) int {
	n := len(s.Cases)
	for _, sub := range s.Suites {
		n += countCases(sub)
	}
	return n
}

// ParseJestJSON reads `jest --json`: each test is "file describe/…/title". Todo, pending and
// skipped tests are skips; a file that failed with no test results did not load.
func ParseJestJSON(out, root string) (TestRun, error) {
	r := TestRun{Tests: map[string]string{}}
	start := strings.Index(out, "{")
	if start < 0 {
		return r, errors.New("no Jest JSON report in the output")
	}
	var rep struct {
		TestResults *[]struct {
			Name             string `json:"name"`
			Status           string `json:"status"`
			AssertionResults []struct {
				AncestorTitles []string `json:"ancestorTitles"`
				Title          string   `json:"title"`
				Status         string   `json:"status"`
			} `json:"assertionResults"`
		} `json:"testResults"`
	}
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&rep); err != nil {
		return r, errors.New("unreadable Jest JSON report: " + err.Error())
	}
	if rep.TestResults == nil {
		return r, errors.New("not a Jest JSON report: no testResults")
	}
	for _, f := range *rep.TestResults {
		file := relTo(root, f.Name)
		if f.Status == "failed" && len(f.AssertionResults) == 0 {
			r.BrokenPackages = append(r.BrokenPackages, file)
		}
		for _, a := range f.AssertionResults {
			r.Tests[file+" "+strings.Join(append(append([]string{}, a.AncestorTitles...), a.Title), "/")] = jestStatus(a.Status)
		}
	}
	sort.Strings(r.BrokenPackages)
	return r, nil
}

func jestStatus(s string) string {
	switch s {
	case "passed":
		return Pass
	case "failed":
		return Fail
	}
	return Skip // pending, skipped, todo, disabled
}

// ParseLCOV reads an lcov tracefile into a coverage profile: each DA line is one line of code,
// covered when its count is above zero. Other records (functions, branches, totals) are not
// needed for doc 06's line criteria.
func ParseLCOV(text, root string) (Profile, error) {
	p := Profile{Blocks: map[string][]block{}}
	file := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SF:"):
			file = relTo(root, strings.TrimPrefix(line, "SF:"))
		case line == "end_of_record":
			file = ""
		case strings.HasPrefix(line, "DA:"):
			if file == "" {
				return p, errors.New("unreadable lcov report: a DA line outside a file record")
			}
			n, count, ok := lcovLine(strings.TrimPrefix(line, "DA:"))
			if !ok {
				return p, errors.New("unreadable lcov line: " + line)
			}
			p.Blocks[file] = append(p.Blocks[file], block{start: n, end: n, stmts: 1, covered: count > 0})
		}
	}
	return p, nil
}

func lcovLine(s string) (int, int, bool) {
	parts := strings.Split(s, ",")
	if len(parts) < 2 {
		return 0, 0, false
	}
	n, err1 := strconv.Atoi(parts[0])
	count, err2 := strconv.Atoi(parts[1])
	return n, count, err1 == nil && err2 == nil
}

// relTo makes a report's path relative to the worktree when it lies inside it.
func relTo(root, p string) string {
	if rel, ok := strings.CutPrefix(p, strings.TrimSuffix(root, "/")+"/"); ok {
		return rel
	}
	return strings.TrimPrefix(p, "./")
}

// ESLintLines turns `eslint --format json` into one finding per line, `path:line:col: rule
// message`, the shape NewLines compares with the baseline (ADR 043's lint-lines). With rules
// named, only their findings are kept (the complexity gate's).
func ESLintLines(out, root string, rules ...string) ([]string, error) {
	start := strings.Index(out, "[")
	if start < 0 {
		return nil, errors.New("no ESLint JSON report in the output")
	}
	var files []struct {
		FilePath string `json:"filePath"`
		Messages []struct {
			RuleID  string `json:"ruleId"`
			Line    int    `json:"line"`
			Column  int    `json:"column"`
			Message string `json:"message"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&files); err != nil {
		return nil, errors.New("unreadable ESLint JSON report: " + err.Error())
	}
	var lines []string
	for _, f := range files {
		for _, m := range f.Messages {
			if len(rules) > 0 && !slices.Contains(rules, m.RuleID) {
				continue
			}
			rule := m.RuleID
			if rule == "" {
				rule = "parse" // a file ESLint could not parse
			}
			lines = append(lines, relTo(root, f.FilePath)+":"+strconv.Itoa(m.Line)+":"+strconv.Itoa(m.Column)+": "+rule+" "+m.Message)
		}
	}
	return lines, nil
}
