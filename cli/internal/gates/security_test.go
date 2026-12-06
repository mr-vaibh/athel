package gates

import (
	"strings"
	"testing"
)

func TestGosecLines(t *testing.T) {
	out := "main.go:1:1: G114: no timeouts (gosec)\napi/a.go:3:1: exported func (revive)\n2 issues:\n"
	if got := GosecLines(out); got != "main.go:1:1: G114: no timeouts (gosec)\n" {
		t.Errorf("%q", got)
	}
}

func TestDependencyChanged(t *testing.T) {
	if !DependencyChanged([]string{"src/a.go", "go.sum"}) || !DependencyChanged([]string{"web/package-lock.json"}) || DependencyChanged([]string{"src/go.go"}) {
		t.Error("dependency manifests and lockfiles, at any depth")
	}
}

func TestSecretsIn(t *testing.T) {
	got := SecretsIn(map[string]string{
		"src/a.go":   "token := \"ghp_0123456789abcdefghijABCDEFGHIJ012345\"\n",
		"src/b.go":   "x := 1\n",
		"config.env": "DB_PASSWORD=hunter2hunter2\n",
	})
	if len(got) != 2 || !strings.Contains(got[0], "config.env") || !strings.Contains(got[1], "src/a.go (github-token)") || strings.Contains(strings.Join(got, ""), "ghp_") {
		t.Errorf("by file and kind, never the value: %q", got)
	}
}

func TestVulnerabilities(t *testing.T) {
	out := "=== Symbol Results ===\n\nVulnerability #1: GO-2026-6859\n    HTTP/1 server crash in net/http\n" +
		"  More info: https://pkg.go.dev/vuln/GO-2026-6859\n  Standard library\n    Found in: net/http@go1.27.3\n" +
		"    Fixed in: net/http@go1.27.4\n    Example traces found:\n      #1: main.go:15:31: users.main calls http.ListenAndServe\n\n" +
		"Vulnerability #2: GO-2026-0002\n  Module: example.com/evil\n    Found in: example.com/evil@v1.0.0\n    Fixed in: N/A\n" +
		"Vulnerability #3: GO-2026-0003\n"
	tests := []struct {
		id, text string
	}{
		{"GO-2026-6859", "GO-2026-6859 in net/http@go1.27.3 (the Go toolchain), fixed in net/http@go1.27.4"},
		{"GO-2026-0002", "GO-2026-0002 in example.com/evil@v1.0.0, with no fixed version"},
		{"GO-2026-0003", "GO-2026-0003"},
	}
	got := Vulnerabilities(out)
	if len(got) != len(tests) {
		t.Fatalf("%d findings, want %d: %v", len(got), len(tests), got)
	}
	for i, tt := range tests {
		if got[i].ID != tt.id || got[i].String() != tt.text {
			t.Errorf("#%d: %s %q, want %s %q", i+1, got[i].ID, got[i].String(), tt.id, tt.text)
		}
	}
}

func TestMayChangeDependencies(t *testing.T) {
	tests := []struct {
		paths []string
		want  bool
	}{
		{[]string{"go.mod"}, true},
		{[]string{"api/user.go", "phone/**"}, true},
		{[]string{"api/user.go", "api/user_test.go"}, false},
		{nil, false},
	}
	for _, tt := range tests {
		if got := MayChangeDependencies(tt.paths); got != tt.want {
			t.Errorf("%v: %v, want %v", tt.paths, got, tt.want)
		}
	}
}

func TestSecurityGateDefault(t *testing.T) {
	var sec Gate
	for _, g := range Builtin().Defaults(Go, Repo{}) {
		if g.ID == "security-scan" {
			sec = g
		}
	}
	if sec.Waivable != SecurityOwner || sec.Stage != Full || sec.Pass != Security || strings.Join(sec.Command, " ") != "golangci-lint run --allow-parallel-runners --enable-only gosec ./..." {
		t.Errorf("%+v", sec)
	}
}

func TestNpmAudit(t *testing.T) {
	out := `npm warn audit
{"auditReportVersion":2,"vulnerabilities":{
 "minimist":{"name":"minimist","severity":"critical","range":"<=0.2.3","via":[{"source":1096416,"name":"minimist","title":"Prototype Pollution","url":"https://github.com/advisories/GHSA-xvch-5gv4-984h","severity":"critical","range":"<0.2.4"}],"fixAvailable":true},
 "mkdirp":{"name":"mkdirp","severity":"critical","range":"0.4.1 - 0.5.1","via":["minimist"],"fixAvailable":{"name":"mkdirp","version":"1.0.4","isSemVerMajor":true}},
 "left":{"name":"left","severity":"low","range":"*","via":[{"source":42,"name":"left","url":""}],"fixAvailable":false},
 "lodash":{"name":"lodash","severity":"high","range":"<4.17.21","via":[{"source":1,"url":"https://github.com/advisories/GHSA-35jh-r3h4-6jhm"}],"fixAvailable":{"name":"lodash","version":"4.17.21"}}}}`
	got, err := NpmAudit(out)
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, v := range got {
		s = append(s, v.String())
	}
	want := []string{
		"GHSA-35jh-r3h4-6jhm in lodash@<4.17.21, fixed in lodash@4.17.21",
		"GHSA-xvch-5gv4-984h in minimist@<=0.2.3, fixed in the version npm audit fix installs",
		"npm-42 in left@*, with no fixed version",
	}
	if strings.Join(s, "|") != strings.Join(want, "|") {
		t.Errorf("%q", s)
	}
	if clean, err := NpmAudit(`{"vulnerabilities":{}}`); err != nil || len(clean) != 0 {
		t.Errorf("a clean audit: %v %v", clean, err)
	}
	for _, bad := range []string{"npm ERR! network", `{"error": {"code": "ENOAUDIT"}}`, `{"vulnerabilities": 3}`} {
		if _, err := NpmAudit(bad); err == nil {
			t.Errorf("%q must be an error, never a clean audit", bad)
		}
	}
}

func TestPipAudit(t *testing.T) {
	two := `{"dependencies":[{"name":"jinja2","version":"2.11.2","vulns":[{"id":"PYSEC-2021-66","fix_versions":["2.11.3","3.0.0"],"aliases":["CVE-2020-28493"]}]},
 {"name":"requests","version":"2.32.3","vulns":[]},{"name":"old","version":"1.0","vulns":[{"id":"GHSA-aaaa-bbbb-cccc","fix_versions":[]}]}],"fixes":[]}`
	got, err := PipAudit("Found 2 known vulnerabilities\n" + two)
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, v := range got {
		s = append(s, v.String())
	}
	if strings.Join(s, "|") != "GHSA-aaaa-bbbb-cccc in old@1.0, with no fixed version|PYSEC-2021-66 in jinja2@2.11.2, fixed in jinja2@2.11.3" {
		t.Errorf("%q", s)
	}
	if one, err := PipAudit(`[{"name":"jinja2","version":"2.11.2","vulns":[{"id":"PYSEC-2021-66","fix_versions":["2.11.3"]}]}]`); err != nil || len(one) != 1 {
		t.Errorf("pip-audit 1's list: %v %v", one, err)
	}
	for _, bad := range []string{"ERROR: network", `{"error": 1}`, "[3]"} {
		if _, err := PipAudit(bad); err == nil {
			t.Errorf("%q must be an error", bad)
		}
	}
	if !DependencyChanged([]string{"svc/requirements.txt"}) || !DependencyChanged([]string{"poetry.lock"}) {
		t.Error("Python manifests are dependency changes")
	}
}
