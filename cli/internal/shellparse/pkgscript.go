package shellparse

import (
	"encoding/json"
	"path"
	"strings"
)

// packageManagers run package.json scripts: `npm run x`, `npm test`, and for pnpm and yarn also
// a bare script name.
var packageManagers = map[string]bool{"npm": true, "pnpm": true, "yarn": true}

// runVerbs run the script named after them; scriptVerbs are scripts of their own name.
var (
	runVerbs    = map[string]bool{"run": true, "run-script": true, "rum": true, "urn": true}
	scriptVerbs = map[string]string{"test": "test", "t": "test", "tst": "test", "start": "start", "stop": "stop", "restart": "restart"}
	dirOptions  = map[string]bool{"--prefix": true, "-C": true, "--cwd": true, "--dir": true}
)

// packageScript expands a package manager's script into the commands of its body, with the pre
// and post scripts around it (npm and Yarn 1 run them; listing them for pnpm too only adds
// scrutiny). Anything that cannot be read records the bare call, as an unknown make target does
// (M5.5-plan G9).
func (w *walker) packageScript(c Command, base string) {
	dir, name, extra, ok := scriptCall(base, c.Args[1:])
	if !ok || w.p.opts.ReadFile == nil {
		w.record(c)
		return
	}
	scripts, ok := w.readScripts(path.Join(dir, "package.json"))
	if !ok || scripts[name] == "" {
		w.record(c)
		return
	}
	for _, s := range []string{"pre" + name, name, "post" + name} {
		body, ok := scripts[s]
		if !ok {
			continue
		}
		if s == name && len(extra) > 0 {
			body += " " + strings.Join(extra, " ")
		}
		w.parseNested(body, base+" "+s, c)
	}
}

func (w *walker) readScripts(file string) (map[string]string, bool) {
	src, err := w.p.opts.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(src, &pkg) != nil {
		return nil, false
	}
	return pkg.Scripts, true
}

// scriptCall reads the folder, the script name and the arguments passed on to the script. ok is
// false when the call runs no script or any word is unknown.
func scriptCall(base string, args []Word) (dir, name string, extra []string, ok bool) {
	dir, pos, ok := scriptWords(args)
	if !ok || len(pos) == 0 {
		return "", "", nil, false
	}
	verb, rest := pos[0].Value, pos[1:]
	switch {
	case runVerbs[verb] && len(rest) > 0:
		name, rest = rest[0].Value, rest[1:]
	case scriptVerbs[verb] != "":
		name = scriptVerbs[verb]
	case base != "npm":
		name = verb // pnpm and yarn run a script named by its bare name
	default:
		return "", "", nil, false
	}
	for _, a := range rest {
		if a.Value != "--" || len(extra) > 0 {
			extra = append(extra, quote(a))
		}
	}
	return dir, name, extra, true
}

// scriptWords splits the call into its folder option and its positional words; the manager's own
// flags before the script name are dropped. ok is false when a word is unknown.
func scriptWords(args []Word) (string, []Word, bool) {
	dir := ""
	var pos []Word
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case !a.Known:
			return "", nil, false
		case len(pos) == 0 && dirOptions[a.Value] && i+1 < len(args):
			if !args[i+1].Known {
				return "", nil, false
			}
			dir = args[i+1].Value
			i++
		case len(pos) < 2 && strings.HasPrefix(a.Value, "-") && a.Value != "--":
		default:
			pos = append(pos, a)
		}
	}
	return dir, pos, true
}

// envRunners run a command inside the project's Python environment: `uv run`, `poetry run`,
// `pipenv run`. The runner is recorded (uv may install first) and the command it runs is judged
// as if typed (M5.5-plan task 9).
var envRunners = map[string]bool{"uv": true, "poetry": true, "pipenv": true}

// runnerValueFlags take a value: the next word is not the command.
var runnerValueFlags = map[string]bool{"--with": true, "--python": true, "-p": true, "--project": true, "--directory": true,
	"--env-file": true, "--extra": true, "--group": true, "--package": true, "-C": true}

func (w *walker) envRunner(c Command, via string) {
	w.record(c)
	args := c.Args[2:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case !a.Known:
			w.p.unparseable("%s runs a command computed at run time", via)
			return
		case runnerValueFlags[a.Value]:
			i++
		case strings.HasPrefix(a.Value, "-"):
		default:
			words := make([]string, 0, len(args)-i)
			for _, r := range args[i:] {
				words = append(words, quote(r))
			}
			w.parseNested(strings.Join(words, " "), via, c)
			return
		}
	}
}

func isEnvRun(base string, c Command) bool {
	return envRunners[base] && len(c.Args) > 2 && c.Args[1].Known && c.Args[1].Value == "run"
}
