# Environment and tooling

## Setup: normal system-wide tools

The project runs on the owner's own machine with tools installed system-wide by Homebrew.
There is no project-local toolchain and no environment script: plain `go`, `gh` and
`golangci-lint` from `PATH`. (Sessions 1–2 ran on a borrowed machine with a project-local
`./.tools/` folder and `scripts/env.sh`; both were removed in the `docs/personal-machine` PR.)

## Tools (2026-11-09, macOS arm64, Homebrew 7.0.12)

| Tool | Version | Installed with | Why this version |
|---|---|---|---|
| Go | 1.27.3 | `brew upgrade go` | Latest stable on go.dev (`https://go.dev/dl/?mode=json`), as CLAUDE.md requires. `go.mod` says `go 1.27` |
| golangci-lint | 2.15.0 | `brew install golangci-lint` | Must be v2; CI pins v2.15.0 (`.github/workflows/ci.yml`) |
| gh | 2.103.3 | `brew upgrade gh` | Any 2.x works |
| git | 2.50.1 (Apple Git-155) | pre-installed | |
| Claude Code | 2.1.311 | pre-installed | For live plugin checks (`claude --plugin-dir ./plugin`) |
| PostgreSQL | 17.9 | `brew install postgresql@17` (already present) | M4 migration gate (owner approved 2026-11-14, Q2). Tests start a throwaway server with `initdb` and `pg_ctl` in a temp folder, never the system one |
| govulncheck | 1.9.0 | `go install golang.org/x/vuln/cmd/govulncheck@v1.9.0` | M4 dependency audit (owner approved 2026-11-14, Q3). It may reach only `vuln.go.dev`, Go's official vulnerability database |
| Node.js and npm | 26.8.1, npm 11.19.0 | pre-installed (Homebrew) | M5.5: the fixture's TypeScript services; Node 26 runs `.ts` tests natively. CI pins Node 26 (`actions/setup-node`) |
| Python | 3.12.12 | pre-installed (Homebrew) | M5.5: the fixture's Python service (`loyalty`); CI pins 3.12 (`actions/setup-python`) |

The M5.5 scenario (`tests/scenarios/m55-gates`) and the TypeScript and Python gates install the
fixture's locked dev dependencies from the npm registry and PyPI (owner approved 2026-12-06,
M5.5-plan Q1). The lockfiles are `package-lock.json` and pinned `requirements-dev.txt` in
`tests/fixtures/shop/testdata/repos/{payments,notifications,loyalty}`; regenerate them with
`npm install --save-exact --ignore-scripts` or a venv and `pip freeze`, never by hand.

Homebrew verifies each bottle's SHA-256 against the formula before installing.

Keep the local golangci-lint on the same version CI pins. When CI's pin changes, upgrade the
local one too (`brew upgrade golangci-lint`), or lint results can differ between the two.

## GitHub access

- Repository: `github.com/mr-vaibh/athel`.
- `gh` is logged in system-wide. On this machine the active account is `vs-snabbit`, through
  a `GITHUB_TOKEN` environment variable. The owner chose this on 2026-11-09
  (`docs/context/decisions-from-chat.md`). That account needs **Write** access to the
  repository, granted as a collaborator.
- Git pushes go over HTTPS with the same `gh` credentials, through gh's git credential helper
  (`gh auth setup-git`, already configured on this machine).
- The commit identity is set per repository, never globally:
  ```sh
  git config user.name "mr-vaibh"
  git config user.email "shuklavaibhav336@gmail.com"
  ```

## Setting up a fresh machine from zero

```sh
brew install go golangci-lint gh        # Go latest stable; golangci-lint v2 (match CI's pin)
brew install postgresql@17              # M4 migration gate (tests only)
go install golang.org/x/vuln/cmd/govulncheck@v1.9.0   # M4 dependency audit
brew install node python@3.12           # M5.5 TypeScript and Python gates (Node 26, Python 3.12)
gh auth login && gh auth setup-git     # an account with write access to mr-vaibh/athel
git clone https://github.com/mr-vaibh/athel.git && cd athel
git config user.name "mr-vaibh" && git config user.email "shuklavaibhav336@gmail.com"
scripts/check.sh                        # must pass before any work starts
```

## Build, test, lint, benchmark

```sh
scripts/check.sh            # everything CI runs: build, vet, golangci-lint, race tests + per-package 90% coverage gate
go build -o plugin/bin/athel ./cli/cmd/athel   # host binary for local plugin testing
claude plugin validate ./plugin                 # validate the plugin manifest and layout
claude --plugin-dir ./plugin                    # try the plugin for one session (never installs it)
```

Pipe the gate only with `set -o pipefail; scripts/check.sh | …`, or a failure is hidden. The gate
runs tests with `-count=1`, because Go's test cache cannot see the tests that build the binary.

Hook latency (M0 exit criterion: p95 < 50 ms):

```sh
scripts/build-plugin.sh
go run ./tests/bench/hooklatency -binary plugin/bin/athel -n 1000          # end to end, real process spawns
go test -run=NONE -bench=BenchmarkPreToolUseInProcess -benchmem ./cli/internal/cli/   # in-process path
```

Red-team and allow-list suites, guardrail scenario (M1 exit criteria):

```sh
go test -count=1 -v -run 'TestRedTeamSuite|TestAllowListSuite|TestCoveragePerGroup' ./tests/redteam/
go test -count=1 ./tests/scenarios/...
```

## Test hygiene (applies on every machine)

Never run cloud CLIs (gcloud, aws, kubectl against real clusters) to test Athel. Its tests only
*classify* commands such as `kubectl delete` or `gcloud run deploy`; nothing executes them.
Every test and bench that spawns `athel` passes a minimal environment with a temporary `HOME`, so
the real kube, gcloud and aws config files are never read. Keep it that way in new tests. Live
Claude Code checks use `claude --plugin-dir ./plugin` against a temporary fixture workspace
only, never by installing the plugin into user settings.

The network-deny test (`tests/sandbox`, doc 08 Practices) has two parts:
- **The journey:** a change from `init` to an approved plan runs under a sandbox that denies
  network access. That is `sandbox-exec` on macOS (built in), or `unshare -rn` on Linux where
  the kernel allows unprivileged user namespaces. The test proves the sandbox works with a
  connection to its own listener on 127.0.0.1; nothing leaves the machine. Where neither
  sandbox is available (GitHub's Ubuntu runners restrict user namespaces), the journey is
  skipped with its reason.
- **The dependency check:** the `athel` binary must not link Go's network packages. This part
  runs everywhere.

## Removing everything

The tools are ordinary Homebrew formulae (`brew uninstall go golangci-lint gh`). Go keeps its
module and build caches in its default locations (`go env GOMODCACHE GOCACHE`; remove with
`go clean -modcache -cache`). Athel's tests write only to temporary directories they delete.
