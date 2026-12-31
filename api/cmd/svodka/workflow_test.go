package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// workflow holds the parts of a workflow the tests look at. Owners of private
// copies edit daily.yml, and GitHub accepts several YAML forms for the same key,
// so jobs stay raw until needed and polymorphic keys are decoded as any.
type workflow struct {
	Permissions any                  `yaml:"permissions"`
	Jobs        map[string]yaml.Node `yaml:"jobs"`
}

type reportJob struct {
	Needs       any    `yaml:"needs"`
	If          string `yaml:"if"`
	Permissions any    `yaml:"permissions"`
	Steps       []struct {
		Shell string            `yaml:"shell"`
		Env   map[string]string `yaml:"env"`
		Run   string            `yaml:"run"`
	} `yaml:"steps"`
}

// parseWorkflow parses a workflow and its report-failure job; the job is nil
// when the workflow has none.
func parseWorkflow(raw []byte) (workflow, *reportJob, error) {
	var wf workflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		return workflow{}, nil, err
	}
	node, ok := wf.Jobs["report-failure"]
	if !ok {
		return wf, nil, nil
	}
	var report reportJob
	if err := node.Decode(&report); err != nil {
		return workflow{}, nil, fmt.Errorf("job report-failure: %w", err)
	}
	return wf, &report, nil
}

// loadWorkflow parses the daily workflow. Owners of private copies may keep their
// own daily.yml without the report job, so its absence skips rather than fails.
func loadWorkflow(t *testing.T) (workflow, reportJob) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "daily.yml"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no daily.yml")
	}
	if err != nil {
		t.Fatalf("read workflow: %v", err)
	}
	wf, report, err := parseWorkflow(raw)
	if err != nil {
		t.Fatalf("parse workflow: %v", err)
	}
	if report == nil {
		t.Skip("daily.yml has no report-failure job")
	}
	return wf, *report
}

// grantsIssuesWrite reports whether a permissions value, either a mapping or a
// shorthand such as write-all, lets the token write issues.
func grantsIssuesWrite(permissions any) bool {
	if m, ok := permissions.(map[string]any); ok {
		return m["issues"] == "write"
	}
	return permissions == "write-all"
}

// reportJobProblems returns what is wrong with the failure report setup.
func reportJobProblems(wf workflow, report reportJob) []string {
	var problems []string
	addf := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if grantsIssuesWrite(wf.Permissions) {
		addf("top-level permissions: got %v, want no issues: write", wf.Permissions)
	}
	var digestConcurrency any
	for name, node := range wf.Jobs {
		var job struct {
			Permissions any `yaml:"permissions"`
			Concurrency any `yaml:"concurrency"`
		}
		if err := node.Decode(&job); err != nil {
			addf("job %s: %v", name, err)
			continue
		}
		if name != "report-failure" && grantsIssuesWrite(job.Permissions) {
			addf("job %s: got issues: write, want only report-failure to have it", name)
		}
		if name == "digest" {
			digestConcurrency = job.Concurrency
		}
	}
	if m, ok := report.Permissions.(map[string]any); !ok || len(m) != 1 || m["issues"] != "write" {
		addf("report-failure permissions: got %v, want exactly issues: write", report.Permissions)
	}

	if list, ok := report.Needs.([]any); report.Needs != "digest" && (!ok || len(list) != 1 || list[0] != "digest") {
		addf("needs: got %v, want digest", report.Needs)
	}
	for _, want := range []string{
		"always()",
		"needs.digest.result == 'failure'",
		"needs.digest.result == 'cancelled' && github.event_name == 'schedule'",
	} {
		if !strings.Contains(report.If, want) {
			addf("if: got %q, want it to contain %q", report.If, want)
		}
	}

	// The string form names the group and leaves cancel-in-progress off.
	group, cancel := digestConcurrency, any(nil)
	if m, ok := digestConcurrency.(map[string]any); ok {
		group, cancel = m["group"], m["cancel-in-progress"]
	}
	if group != "telegram-session" || (cancel != nil && cancel != false) {
		addf("digest concurrency: got %v, want group telegram-session without cancel", digestConcurrency)
	}
	return problems
}

func TestWorkflowReportJob(t *testing.T) {
	wf, report := loadWorkflow(t)
	for _, p := range reportJobProblems(wf, report) {
		t.Error(p)
	}
}

func TestWorkflowForms(t *testing.T) {
	const report = `
  report-failure:
    needs: [digest]
    if: always() && (needs.digest.result == 'failure' || (needs.digest.result == 'cancelled' && github.event_name == 'schedule'))
    permissions:
      issues: write
`
	// An owner's own job, using forms the template does not.
	const extra = `
  notify:
    needs: [digest, lint]
    permissions: read-all
    concurrency: notify
    if: false
`
	const digest = `
jobs:
  digest:
    concurrency: telegram-session
`
	tests := []struct {
		name       string
		yaml       string
		wantReport bool
		want       string // substring of the only problem; "" for none
	}{
		{name: "no report job", yaml: "permissions: read-all" + digest + extra},
		{name: "other forms", yaml: "permissions: read-all" + digest + extra + report, wantReport: true},
		{name: "top-level issues write", yaml: "permissions:\n  issues: write" + digest + report,
			wantReport: true, want: "top-level permissions"},
		{name: "top-level write-all", yaml: "permissions: write-all" + digest + report,
			wantReport: true, want: "top-level permissions"},
		{name: "job issues write", yaml: digest + "  other:\n    permissions:\n      issues: write\n" + report,
			wantReport: true, want: "job other"},
		{name: "job write-all", yaml: digest + "  other:\n    permissions: write-all\n" + report,
			wantReport: true, want: "job other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf, job, err := parseWorkflow([]byte(tt.yaml))
			if err != nil {
				t.Fatalf("parse workflow: %v", err)
			}
			if (job != nil) != tt.wantReport {
				t.Fatalf("report job: got %v, want present %v", job, tt.wantReport)
			}
			if job == nil {
				return
			}
			got := reportJobProblems(wf, *job)
			if tt.want == "" {
				if len(got) != 0 {
					t.Errorf("problems: got %q, want none", got)
				}
			} else if len(got) != 1 || !strings.Contains(got[0], tt.want) {
				t.Errorf("problems: got %q, want one about %q", got, tt.want)
			}
		})
	}
}

// ghStub records every call, one file per call with NUL-separated arguments, and
// answers `issue list` by applying the real jq to a fixture.
const ghStub = `#!/usr/bin/env bash
n=$(ls "$STUB_LOG" | wc -l)
printf '%s\0' "$@" > "$STUB_LOG/$((n))"
case "$1 $2" in
"issue list")
	[ -z "$STUB_LIST_FAIL" ] || exit 1
	filter=
	while [ $# -gt 0 ]; do
		case "$1" in
		--app | --app=* | --author | --author=*) exit 1 ;;
		--jq) filter=$2 ;;
		esac
		shift
	done
	jq -r "$filter" <<<"$STUB_ISSUES"
	;;
"issue create")
	echo "https://github.example/$GH_REPO/issues/9"
	;;
"api "*)
	[ -z "$STUB_REJECT_ASSIGNEE" ] || exit 1
	;;
esac
`

func TestWorkflowReportScript(t *testing.T) {
	_, report := loadWorkflow(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
	}
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not found")
	}

	if len(report.Steps) != 1 {
		t.Fatalf("steps: got %d, want 1", len(report.Steps))
	}
	step := report.Steps[0]
	if step.Shell != "bash" {
		t.Errorf("shell: got %q, want bash", step.Shell)
	}
	if strings.Contains(step.Run, "${{") {
		t.Error("run: got an expression in the script, want values passed through env only")
	}

	const (
		runURL    = "https://github.example/o/r/actions/runs/1"
		readmeURL = "https://github.example/o/r/blob/HEAD/README.md#if-a-run-fails"
	)
	values := map[string]string{
		"GH_TOKEN":   "stub-token",
		"GH_REPO":    "o/r",
		"OWNER":      "o",
		"RUN_URL":    runURL,
		"README_URL": readmeURL,
	}
	// The step must see nothing that could end up in the issue, secrets above all.
	for name, expr := range step.Env {
		if _, ok := values[name]; !ok || strings.Contains(expr, "secrets.") {
			t.Errorf("step env: got unexpected %s=%q", name, expr)
		}
	}

	const (
		botIssue   = `[{"number":7,"title":"Daily digest failed","author":{"login":"app/github-actions"}}]`
		otherIssue = `[{"number":5,"title":"Daily digest failed","author":{"login":"someone"}},` +
			`{"number":6,"title":"Another","author":{"login":"app/github-actions"}}]`
	)
	tests := []struct {
		name    string
		env     []string
		wantErr bool
		want    []string // subcommands in call order; "assign" is the REST call
	}{
		{name: "no open issue", env: []string{"STUB_ISSUES=[]"},
			want: []string{"list", "create", "assign"}},
		{name: "same title by another author", env: []string{"STUB_ISSUES=" + otherIssue},
			want: []string{"list", "create", "assign"}},
		{name: "open bot issue", env: []string{"STUB_ISSUES=" + botIssue},
			want: []string{"list", "comment"}},
		{name: "assignee rejected", env: []string{"STUB_ISSUES=[]", "STUB_REJECT_ASSIGNEE=1"},
			want: []string{"list", "create", "assign"}},
		{name: "list error", env: []string{"STUB_LIST_FAIL=1"}, wantErr: true,
			want: []string{"list"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, logDir := t.TempDir(), t.TempDir()
			script := filepath.Join(dir, "step.sh")
			if err := os.WriteFile(script, []byte(step.Run), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(ghStub), 0o700); err != nil {
				t.Fatal(err)
			}

			cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", script)
			cmd.Env = []string{
				"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"STUB_LOG=" + logDir,
			}
			for name := range step.Env {
				cmd.Env = append(cmd.Env, name+"="+values[name])
			}
			cmd.Env = append(cmd.Env, tt.env...)
			out, err := cmd.CombinedOutput()
			if (err != nil) != tt.wantErr {
				t.Fatalf("got err %v, want error %v; output:\n%s", err, tt.wantErr, out)
			}

			var got []string
			for _, args := range ghCalls(t, logDir) {
				call := args[1]
				if args[0] == "api" {
					call = "assign"
				}
				got = append(got, call)

				switch call {
				case "create":
					body := flagValue(args, "--body")
					for _, want := range []string{runURL, readmeURL} {
						if !strings.Contains(body, want) {
							t.Errorf("body: got %q, want it to contain %q", body, want)
						}
					}
					if title := flagValue(args, "--title"); title != "Daily digest failed" {
						t.Errorf("title: got %q, want %q", title, "Daily digest failed")
					}
				case "assign":
					if args[1] != "repos/o/r/issues/9/assignees" || flagValue(args, "-f") != "assignees[]=o" {
						t.Errorf("assign: got %q, want owner o on the new issue 9", args)
					}
				case "comment":
					if args[2] != "7" || !strings.Contains(flagValue(args, "--body"), runURL) {
						t.Errorf("comment: got %q, want issue 7 with the run URL", args)
					}
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("gh calls: got %v, want %v; output:\n%s", got, tt.want, out)
			}
		})
	}
}

// ghCalls returns the arguments of every stub call in order.
func ghCalls(t *testing.T, dir string) [][]string {
	t.Helper()
	var calls [][]string
	for i := 0; ; i++ {
		raw, err := os.ReadFile(filepath.Join(dir, strconv.Itoa(i)))
		if errors.Is(err, fs.ErrNotExist) {
			return calls
		}
		if err != nil {
			t.Fatal(err)
		}
		var args []string
		for _, a := range bytes.Split(bytes.TrimSuffix(raw, []byte{0}), []byte{0}) {
			args = append(args, string(a))
		}
		calls = append(calls, args)
	}
}

// flagValue returns the argument following name, or "" if there is none.
func flagValue(args []string, name string) string {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}
