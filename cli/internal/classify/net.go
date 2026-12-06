package classify

import (
	"path"
	"slices"
	"strings"

	"github.com/mr-vaibh/athel/cli/internal/shellparse"
)

var dbClients = map[string]bool{"psql": true, "mysql": true, "mariadb": true, "mongosh": true, "mongo": true, "redis-cli": true,
	"clickhouse-client": true, "cqlsh": true, "sqlcmd": true, "cockroach": true, "pgcli": true, "mycli": true}

var readOnlySQL = []string{"select", "show", "explain", "describe", "desc", "with", "\\d", "\\l", "\\dt"}

// dbClient: any database access is W3 (doc 04: any database write) unless the query is given
// literally and is read-only.
func dbClient(name string, cmd shellparse.Command) Action {
	a := Action{Tool: name, Text: text(cmd), Remote: true, Tier: W3}
	_, vals := positionals(cmd.Args[1:], map[string]bool{"-c": true, "--command": true, "-e": true, "--execute": true, "--eval": true,
		"-h": true, "--host": true, "-U": true, "-u": true, "-d": true, "-p": true, "--port": true, "-f": true})
	for _, f := range []string{"-c", "--command", "-e", "--execute", "--eval"} {
		if q, ok := vals[f]; ok && q.Known {
			first := strings.ToLower(strings.TrimSpace(q.Value))
			for _, kw := range readOnlySQL {
				if strings.HasPrefix(first, kw) && !strings.Contains(first, ";") {
					a.Tier = R1
				}
			}
		}
	}
	return a
}

var netTools = map[string]bool{"curl": true, "wget": true, "http": true, "https": true, "xh": true, "httpie": true}

var curlValueFlags = map[string]bool{"-X": true, "--request": true, "-d": true, "--data": true, "--data-raw": true, "--data-binary": true,
	"--data-urlencode": true, "-F": true, "--form": true, "-T": true, "--upload-file": true, "--json": true, "-H": true, "--header": true,
	"-o": true, "--output": true, "-u": true, "--user": true, "-A": true, "-e": true, "--method": true, "--post-data": true,
	"--post-file": true, "-O": true, "--body-data": true, "-w": true, "--max-time": true, "-m": true, "--connect-timeout": true}

var bodyFlags = []string{"-d", "--data", "--data-raw", "--data-binary", "--data-urlencode", "-F", "--form", "-T",
	"--upload-file", "--json", "--post-data", "--post-file", "--body-data"}

// netCommand: GET is a remote read; any other method or a request body is a shared write.
func netCommand(name string, cmd shellparse.Command) Action {
	pos, vals := positionals(cmd.Args[1:], curlValueFlags)
	a := Action{Tool: name, Text: text(cmd), Remote: true, Tier: R1}
	for _, p := range pos {
		if v := known(p); strings.Contains(v, "://") || strings.Contains(v, ".") {
			a.Env.URLs = append(a.Env.URLs, v)
		}
	}
	if method := requestMethod(name, pos, vals); method != "" && method != "GET" && method != "HEAD" && method != "OPTIONS" {
		a.Tier, a.Verb = W2, method
	}
	return a
}

func requestMethod(name string, pos []shellparse.Word, vals map[string]shellparse.Word) string {
	method := strings.ToUpper(flagVal(vals, "-X") + flagVal(vals, "--request") + flagVal(vals, "--method"))
	for _, f := range bodyFlags {
		if _, ok := vals[f]; ok && method == "" {
			method = "POST"
		}
	}
	httpie := name == "http" || name == "https" || name == "xh" || name == "httpie"
	if httpie && len(pos) > 1 && slices.Contains([]string{"POST", "PUT", "PATCH", "DELETE"}, strings.ToUpper(known(pos[0]))) {
		method = strings.ToUpper(known(pos[0]))
	}
	return method
}

var remoteShells = map[string]bool{"ssh": true, "scp": true, "sftp": true, "rsync": true, "mosh": true, "telnet": true}

// remoteShell: running commands or copying files to another machine is W3; copying from a
// remote machine is a remote read.
func remoteShell(name string, cmd shellparse.Command) Action {
	a := Action{Tool: name, Text: text(cmd), Remote: true, Tier: W3}
	if name != "scp" && name != "rsync" {
		return a
	}
	pos, _ := positionals(cmd.Args[1:], map[string]bool{"-P": true, "-i": true, "-e": true, "-o": true, "-F": true})
	if len(pos) < 2 {
		return a
	}
	for _, src := range pos[:len(pos)-1] {
		if s := known(src); !strings.Contains(s, ":") && IsSecretPath(s) {
			a.Tier, a.Forbidden = X, "copies a secret file ("+s+")"
			return a
		}
	}
	if dst := known(pos[len(pos)-1]); !strings.Contains(dst, ":") || strings.HasPrefix(dst, "/") || strings.HasPrefix(dst, ".") {
		a.Tier = R1 // copying from a remote machine to here
	}
	return a
}

// pkgRule says which subcommands of a package tool publish (W3), which only read (R0), and which
// fetch from the network (R1).
type pkgRule struct {
	publish    []string
	read       []string
	fetch      []string // download packages or advisories from the registry (M5.5-plan G9)
	runAny     []string // run an arbitrary package, like npx
	scripts    bool     // a word that is none of these is a package.json script (pnpm, yarn)
	unknown    bool     // runs an arbitrary package
	remoteRead bool     // only reads from the network (a vulnerability database)
}

var (
	nodePublish = []string{"publish", "deprecate", "unpublish", "dist-tag", "owner", "token", "access"}
	nodeRead    = []string{"ls", "list", "why", "version", "--version", "-v", "help", "config", "bin", "root", "prefix"}
	nodeFetch   = []string{"install", "i", "ci", "add", "update", "up", "upgrade", "install-test", "it", "audit", "outdated", "view", "info", "show", "dedupe", "fetch", "import"}
	nodeRunAny  = []string{"exec", "x", "dlx", "create", "init"}
	nodePM      = pkgRule{publish: nodePublish, read: nodeRead, fetch: nodeFetch, runAny: nodeRunAny}
	nodePMbare  = pkgRule{publish: nodePublish, read: nodeRead, fetch: nodeFetch, runAny: nodeRunAny, scripts: true}
)

// scriptRuns are the verbs that run a package.json script. A script call the parser could expand
// never reaches the classifier; one that is still here could not be read (M5.5-plan G9).
var scriptRuns = []string{"run", "run-script", "rum", "urn", "test", "t", "tst", "start", "stop", "restart"}

// nodeTools are a Node repo's own checkers and test runners. They run the repo's code and
// configuration locally, as `go test` does, and are trusted only by name or from
// node_modules/.bin, never from another path (M5.5-plan G9).
var nodeTools = map[string]bool{"node": true, "eslint": true, "prettier": true, "tsc": true, "jest": true, "vitest": true,
	"python": true, "python3": true, "pytest": true, "ruff": true, "mypy": true, "coverage": true}

// toolDirs are where a repo's own tools live in Athel's worktree: Node's and a virtual
// environment's executables.
var toolDirs = []string{"node_modules/.bin/", ".venv/bin/", "venv/bin/"}

// testRunner: Jest and Vitest only run tests; node runs them with --test.
func testRunner(name string, args []shellparse.Word) bool {
	if name == "jest" || name == "vitest" || name == "pytest" {
		return true
	}
	return name == "node" && slices.ContainsFunc(args, func(w shellparse.Word) bool { return w.Known && w.Value == "--test" })
}

// nodeToolPath reports whether name is a Node tool run by name or from the repo's node_modules/.bin.
func nodeToolPath(name string) bool {
	base := path.Base(name)
	if !nodeTools[base] {
		return false
	}
	rel := strings.TrimPrefix(name, "./")
	// relative to the worktree (a gate) or the worktree's own folder named in full (an agent's
	// shell starts at the workspace root and cannot change folder)
	return !strings.Contains(name, "/") || slices.ContainsFunc(toolDirs, func(d string) bool {
		return rel == d+base || strings.HasSuffix(rel, "/"+d+base)
	})
}

var genericPublish = pkgRule{publish: []string{"publish", "deploy", "push", "upload", "release"}}

// Python package managers (M5.5-plan task 9): installs, locks and syncs read PyPI.
var (
	pipRule    = pkgRule{read: []string{"list", "show", "freeze", "check", "--version", "-V", "help", "config", "debug"}, fetch: []string{"install", "download", "wheel", "index", "lock"}}
	uvRule     = pkgRule{publish: []string{"publish"}, read: []string{"--version", "version", "help"}, fetch: []string{"sync", "add", "lock", "remove", "pip", "venv", "python", "export", "tree"}, runAny: []string{"tool", "x"}}
	poetryRule = pkgRule{publish: []string{"publish"}, read: []string{"--version", "show", "check", "help", "env", "config"}, fetch: []string{"install", "add", "update", "lock", "remove", "sync"}}
	pipenvRule = pkgRule{read: []string{"--version", "graph", "--venv"}, fetch: []string{"install", "sync", "update", "lock", "uninstall"}}
)

// pythonModules are the tools `python -m` may run, by module name.
var pythonModules = map[string]string{"pip": "pip", "pytest": "pytest", "mypy": "mypy", "ruff": "ruff", "coverage": "coverage", "pip_audit": "pip-audit",
	"venv": "venv", "compileall": "compileall"}

// localModules are standard-library modules that only write in the folder they run in: an
// environment (venv) or byte-compiled files (compileall, the Python build gate).
var localModules = map[string]bool{"venv": true, "compileall": true}

var pkgRules = map[string]pkgRule{
	"npm": nodePM, "pnpm": nodePMbare, "yarn": nodePMbare, "bun": nodePM,
	"node": {read: []string{"--version", "-v"}}, "eslint": {read: []string{"--version", "-v"}}, "prettier": {read: []string{"--version", "-v"}},
	"tsc": {read: []string{"--version", "-v"}}, "jest": {read: []string{"--version"}}, "vitest": {read: []string{"--version"}},
	"npx": {unknown: true}, "pnpx": {unknown: true}, "bunx": {unknown: true}, "uvx": {unknown: true}, "pipx": {unknown: true},
	"go":    {read: []string{"env", "version", "list", "doc", "help"}},
	"cargo": {publish: []string{"publish", "yank", "owner"}},
	"twine": {publish: []string{"upload", "register"}},
	"pip":   pipRule, "pip3": pipRule, "uv": uvRule, "poetry": poetryRule, "pipenv": pipenvRule,
	// The repo's own Python tools run its code and config locally, as `go test` does (task 9).
	"python": {read: []string{"--version", "-V"}}, "python3": {read: []string{"--version", "-V"}},
	"pytest": {read: []string{"--version"}}, "ruff": {read: []string{"--version", "version"}}, "mypy": {read: []string{"--version"}},
	"coverage": {read: []string{"report", "--version"}},
	// pip-audit reads PyPI's and OSV's advisories (owner, M5.5-plan Q1).
	"pip-audit": {remoteRead: true},
	"gradle":    genericPublish, "./gradlew": genericPublish, "mvn": genericPublish, "./mvnw": genericPublish, "gem": genericPublish,
	"bundle": genericPublish, "rake": genericPublish, "dotnet": genericPublish, "swift": genericPublish, "composer": genericPublish,
	"mix": genericPublish,
	// The Go toolchain's local checkers (M4 gates, ADR 023): they read and at most rewrite files
	// in the folder they run in.
	"gofmt": {}, "goimports": {}, "staticcheck": {},
	"golangci-lint": {read: []string{"version", "help", "linters"}},
	// govulncheck reads Go's vulnerability database at vuln.go.dev (owner's Q3, ADR 023
	// follow-up); nothing else.
	"govulncheck": {remoteRead: true},
}

// dirFlags name the folder a build tool works in: go -C, npm --prefix, yarn --cwd.
var dirFlags = []string{"-C", "--prefix", "--cwd"}

// packageCommand classifies build tools and package managers: installs and builds stay local
// (W0); publishing is irreversible (W3). A folder given with -C, --prefix or --cwd is where the
// command acts, so the plan's rules judge that folder rather than the shell's (subagents cannot
// change their shell's folder).
func packageCommand(name string, cmd shellparse.Command, cwd string) (Action, bool) {
	if a, ok := pythonModule(name, cmd, cwd); ok {
		return a, true
	}
	rule, ok := pkgRules[name]
	if !ok {
		return Action{}, false
	}
	pos, vals := positionals(cmd.Args[1:], map[string]bool{"-C": true, "--prefix": true, "--cwd": true, "-w": true, "--workspace": true})
	sub := ""
	if len(pos) > 0 {
		sub = known(pos[0])
	}
	a := Action{Tool: name, Verb: sub, Text: text(cmd), Tier: W0}
	if testRunner(name, cmd.Args) {
		a.Verb = "test" // QA may run tests (ADR 024), whatever the runner calls its own subcommand
	}
	for _, flag := range dirFlags {
		if w, ok := vals[flag]; ok {
			a.Paths = append(a.Paths, pathOf(cwd, w))
		}
	}
	a.Tier, a.Remote, a.Uncertain = rule.judge(name, sub, cmd.Args)
	return a, true
}

// judge is a package tool's tier for its subcommand: whether it reads the network, publishes,
// runs an arbitrary package, or runs a script the parser could not read.
func (rule pkgRule) judge(name, sub string, args []shellparse.Word) (Tier, bool, string) {
	switch {
	case rule.remoteRead, slices.Contains(rule.fetch, sub):
		return R1, true, ""
	case rule.unknown, slices.Contains(rule.runAny, sub):
		return W0, false, UnknownCommand
	case slices.Contains(rule.publish, sub):
		return W3, true, ""
	case slices.Contains(rule.read, sub):
		return R0, false, ""
	case envRunner[name] && sub == "run":
		// the parser judges the command it runs separately; uv syncs the environment first
		// unless told not to
		if name == "uv" && !hasAnyFlag(args, []string{"--offline", "--no-sync"}) {
			return R1, true, ""
		}
		return W0, false, ""
	case rule.fetch != nil && (slices.Contains(scriptRuns, sub) || rule.scripts && sub != ""):
		return W0, false, Unresolved
	}
	return W0, false, ""
}

// envRunner are the Python environment runners whose `run` the parser unwraps.
var envRunner = map[string]bool{"uv": true, "poetry": true, "pipenv": true}

// pythonModule classifies `python -m module …` as the module's own tool; a module Athel does not
// know runs code it cannot judge.
func pythonModule(name string, cmd shellparse.Command, cwd string) (Action, bool) {
	if name != "python" && name != "python3" {
		return Action{}, false
	}
	for i := 1; i < len(cmd.Args)-1; i++ {
		if !cmd.Args[i].Known || cmd.Args[i].Value != "-m" {
			continue
		}
		module := cmd.Args[i+1]
		tool, known := pythonModules[module.Value]
		switch {
		case !module.Known || !known:
			return Action{Tool: name, Tier: W0, Text: text(cmd), Uncertain: UnknownCommand}, true
		case localModules[tool]:
			return Action{Tool: name, Verb: tool, Tier: W0, Text: text(cmd)}, true
		}
		inner := shellparse.Command{Args: append([]shellparse.Word{{Value: tool, Known: true}}, cmd.Args[i+2:]...)}
		a, _ := packageCommand(tool, inner, cwd)
		a.Text = text(cmd)
		return a, true
	}
	return Action{}, false
}
