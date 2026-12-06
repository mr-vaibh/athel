package gates

import (
	"encoding/json"
	"errors"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mr-vaibh/athel/cli/internal/scrub"
)

// Doc 06's security-scan gate: no new high or critical SAST finding, no new vulnerable
// dependency, no secret. Waivable only by the security owner.

// GosecLines keeps a linter's gosec findings, for comparing with the baseline's.
func GosecLines(out string) string {
	var b strings.Builder
	for _, l := range strings.Split(out, "\n") {
		if strings.HasSuffix(l, "(gosec)") && finding.MatchString(l) {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// manifests are dependency manifests and lockfiles: a change to one is a dependency change,
// which the vulnerability audit checks (doc 06: "on any dependency change").
var manifests = []string{"go.mod", "go.sum", "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock",
	"pyproject.toml", "requirements.txt", "requirements-dev.txt", "poetry.lock", "uv.lock", "Pipfile", "Pipfile.lock", "setup.py", "setup.cfg"}

// DependencyChanged reports whether a changed path is a dependency manifest.
func DependencyChanged(changed []string) bool {
	return slices.ContainsFunc(changed, func(p string) bool { return slices.Contains(manifests, path.Base(p)) })
}

// MayChangeDependencies reports whether a task with these paths may change a dependency
// manifest: it names one, or holds a glob, which may match one.
func MayChangeDependencies(paths []string) bool {
	return DependencyChanged(paths) || slices.ContainsFunc(paths, func(p string) bool { return strings.ContainsAny(p, "*?[") })
}

// SecretsIn lists, by file and kind, what looks like a secret in each file's added lines.
// The value itself is never repeated.
func SecretsIn(added map[string]string) []string {
	s := scrub.New()
	var out []string
	for file, text := range added {
		if _, found := s.String(text); len(found) > 0 {
			kinds := make([]string, 0, len(found))
			for _, f := range found {
				kinds = append(kinds, f.Kind)
			}
			out = append(out, file+" ("+strings.Join(kinds, ", ")+")")
		}
	}
	sort.Strings(out)
	return out
}

// Vuln is one of govulncheck's findings.
type Vuln struct {
	ID       string
	FoundIn  string
	FixedIn  string
	Standard bool // in Go's standard library: only a newer toolchain fixes it
}

// String names the finding with where it is and what fixes it, so the developer can act on
// the gate's detail alone.
func (v Vuln) String() string {
	s := v.ID
	if v.FoundIn == "" {
		return s
	}
	s += " in " + v.FoundIn
	if v.Standard {
		s += " (the Go toolchain)"
	}
	if v.FixedIn == "" || v.FixedIn == "N/A" {
		return s + ", with no fixed version"
	}
	return s + ", fixed in " + v.FixedIn
}

// Vulnerabilities lists govulncheck's findings, in its order.
func Vulnerabilities(out string) []Vuln {
	var got []Vuln
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		if _, id, ok := strings.Cut(t, ": "); ok && strings.HasPrefix(t, "Vulnerability #") {
			got = append(got, Vuln{ID: id})
			continue
		}
		if len(got) == 0 {
			continue
		}
		v := &got[len(got)-1]
		switch {
		case t == "Standard library":
			v.Standard = true
		case strings.HasPrefix(t, "Found in: ") && v.FoundIn == "":
			v.FoundIn = strings.TrimPrefix(t, "Found in: ")
		case strings.HasPrefix(t, "Fixed in: ") && v.FixedIn == "":
			v.FixedIn = strings.TrimPrefix(t, "Fixed in: ")
		}
	}
	return got
}

// NpmAudit lists `npm audit --json`'s advisories (M5.5-plan task 8), one per advisory, by its
// GitHub advisory ID: where it is, and the version npm's fix installs when there is one.
func NpmAudit(out string) ([]Vuln, error) {
	start := strings.Index(out, "{")
	if start < 0 {
		return nil, errors.New("no npm audit JSON in the output")
	}
	var rep struct {
		Vulnerabilities *map[string]struct {
			Name         string            `json:"name"`
			Range        string            `json:"range"`
			Via          []json.RawMessage `json:"via"`
			FixAvailable json.RawMessage   `json:"fixAvailable"`
		} `json:"vulnerabilities"`
	}
	if err := json.NewDecoder(strings.NewReader(out[start:])).Decode(&rep); err != nil {
		return nil, errors.New("unreadable npm audit JSON: " + err.Error())
	}
	if rep.Vulnerabilities == nil {
		return nil, errors.New("not an npm audit report: no vulnerabilities field")
	}
	seen := map[string]bool{}
	var got []Vuln
	for _, v := range *rep.Vulnerabilities {
		for _, raw := range v.Via {
			var adv struct {
				Source int    `json:"source"`
				URL    string `json:"url"`
			}
			if json.Unmarshal(raw, &adv) != nil { // a name: the advisory is listed under that package
				continue
			}
			id := path.Base(adv.URL)
			if adv.URL == "" {
				id = "npm-" + strconv.Itoa(adv.Source)
			}
			if !seen[id] {
				seen[id] = true
				got = append(got, Vuln{ID: id, FoundIn: v.Name + "@" + v.Range, FixedIn: npmFix(v.FixAvailable)})
			}
		}
	}
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	return got, nil
}

// npmFix reads fixAvailable: a package and version, true (npm audit fix finds one), or false.
func npmFix(raw json.RawMessage) string {
	var fix struct{ Name, Version string }
	switch {
	case json.Unmarshal(raw, &fix) == nil && fix.Version != "":
		return fix.Name + "@" + fix.Version
	case string(raw) == "true":
		return "the version npm audit fix installs"
	}
	return ""
}

// PipAudit lists pip-audit's `--format json` advisories (M5.5-plan task 11), by advisory ID, with
// the installed version and the first version that fixes it.
func PipAudit(out string) ([]Vuln, error) {
	start := strings.IndexAny(out, "{[")
	if start < 0 {
		return nil, errors.New("no pip-audit JSON in the output")
	}
	type dep struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Vulns   []struct {
			ID          string   `json:"id"`
			FixVersions []string `json:"fix_versions"`
		} `json:"vulns"`
	}
	var deps []dep
	text := out[start:]
	if text[0] == '{' { // pip-audit 2: {"dependencies": [...], "fixes": [...]}
		var rep struct {
			Dependencies *[]dep `json:"dependencies"`
		}
		if err := json.NewDecoder(strings.NewReader(text)).Decode(&rep); err != nil || rep.Dependencies == nil {
			return nil, errors.New("unreadable pip-audit JSON: no dependencies")
		}
		deps = *rep.Dependencies
	} else if err := json.NewDecoder(strings.NewReader(text)).Decode(&deps); err != nil {
		return nil, errors.New("unreadable pip-audit JSON: " + err.Error())
	}
	var got []Vuln
	for _, d := range deps {
		for _, v := range d.Vulns {
			fix := ""
			if len(v.FixVersions) > 0 {
				fix = d.Name + "@" + v.FixVersions[0]
			}
			got = append(got, Vuln{ID: v.ID, FoundIn: d.Name + "@" + d.Version, FixedIn: fix})
		}
	}
	sort.Slice(got, func(i, j int) bool { return got[i].ID < got[j].ID })
	return got, nil
}
