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
var nodeTools = map[string]bool{"node": true, "eslint": true, "prettier": true, "tsc": true, "jest": true, "vitest": true}

// testRunner: Jest and Vitest only run tests; node runs them with --test.
func testRunner(name string, args []shellparse.Word) bool {
	if name == "jest" || name == "vitest" {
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
	return !strings.Contains(name, "/") || strings.TrimPrefix(name, "./") == "node_modules/.bin/"+base
}

var genericPublish = pkgRule{publish: []string{"publish", "deploy", "push", "upload", "release"}}

var pkgRules = map[string]pkgRule{
	"npm": nodePM, "pnpm": nodePMbare, "yarn": nodePMbare, "bun": nodePM,
	"node": {read: []string{"--version", "-v"}}, "eslint": {read: []string{"--version", "-v"}}, "prettier": {read: []string{"--version", "-v"}},
	"tsc": {read: []string{"--version", "-v"}}, "jest": {read: []string{"--version"}}, "vitest": {read: []string{"--version"}},
	"npx": {unknown: true}, "pnpx": {unknown: true}, "bunx": {unknown: true}, "uvx": {unknown: true}, "pipx": {unknown: true},
	"go":    {read: []string{"env", "version", "list", "doc", "help"}},
	"cargo": {publish: []string{"publish", "yank", "owner"}},
	"twine": {publish: []string{"upload", "register"}},
	"pip":   genericPublish, "pip3": genericPublish, "uv": genericPublish, "poetry": genericPublish, "pipenv": genericPublish,
	"gradle": genericPublish, "./gradlew": genericPublish, "mvn": genericPublish, "./mvnw": genericPublish, "gem": genericPublish,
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
	switch {
	case rule.remoteRead:
		a.Tier, a.Remote = R1, true
	case rule.unknown, slices.Contains(rule.runAny, sub):
		a.Uncertain = UnknownCommand
	case slices.Contains(rule.publish, sub):
		a.Tier, a.Remote = W3, true
	case slices.Contains(rule.read, sub):
		a.Tier = R0
	case slices.Contains(rule.fetch, sub):
		a.Tier, a.Remote = R1, true
	case rule.fetch != nil && (slices.Contains(scriptRuns, sub) || rule.scripts && sub != ""):
		a.Uncertain = Unresolved
	}
	return a, true
}
