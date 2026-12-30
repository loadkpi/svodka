package main

import (
	"bytes"
	"errors"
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

type workflow struct {
	Permissions map[string]string      `yaml:"permissions"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	Needs       string            `yaml:"needs"`
	If          string            `yaml:"if"`
	Permissions map[string]string `yaml:"permissions"`
	Concurrency struct {
		Group            string `yaml:"group"`
		CancelInProgress bool   `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Steps []struct {
		Shell string            `yaml:"shell"`
		Env   map[string]string `yaml:"env"`
		Run   string            `yaml:"run"`
	} `yaml:"steps"`
}

// loadWorkflow parses the daily workflow. Owners of private copies may keep their
// own daily.yml without the report job, so its absence skips rather than fails.
func loadWorkflow(t *testing.T) (workflow, workflowJob) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "daily.yml"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("no daily.yml")
	}
	if err != nil {
		t.Fatalf("read workflow: %v", err)
	}
	var wf workflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("parse workflow: %v", err)
	}
	report, ok := wf.Jobs["report-failure"]
	if !ok {
		t.Skip("daily.yml has no report-failure job")
	}
	return wf, report
}

func TestWorkflowReportJob(t *testing.T) {
	wf, report := loadWorkflow(t)

	if got := wf.Permissions["issues"]; got == "write" {
		t.Errorf("top-level issues permission: got %q, want none", got)
	}
	for name, job := range wf.Jobs {
		if name != "report-failure" && job.Permissions["issues"] == "write" {
			t.Errorf("job %s: got issues: write, want only report-failure to have it", name)
		}
	}
	if len(report.Permissions) != 1 || report.Permissions["issues"] != "write" {
		t.Errorf("report-failure permissions: got %v, want exactly issues: write", report.Permissions)
	}

	if report.Needs != "digest" {
		t.Errorf("needs: got %q, want digest", report.Needs)
	}
	for _, want := range []string{
		"always()",
		"needs.digest.result == 'failure'",
		"needs.digest.result == 'cancelled' && github.event_name == 'schedule'",
	} {
		if !strings.Contains(report.If, want) {
			t.Errorf("if: got %q, want it to contain %q", report.If, want)
		}
	}

	c := wf.Jobs["digest"].Concurrency
	if c.Group != "telegram-session" || c.CancelInProgress {
		t.Errorf("digest concurrency: got %+v, want group telegram-session without cancel", c)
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
	if [ -n "$STUB_REJECT_ASSIGNEE" ]; then
		for a in "$@"; do [ "$a" != --assignee ] || exit 1; done
	fi
	;;
esac
`

func TestWorkflowReportScript(t *testing.T) {
	_, report := loadWorkflow(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not found")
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
		needJQ  bool
		wantErr bool
		want    []string // "subcommand" or "subcommand+assignee", in call order
	}{
		{name: "no open issue", env: []string{"STUB_ISSUES=[]"}, needJQ: true,
			want: []string{"list", "create+assignee"}},
		{name: "same title by another author", env: []string{"STUB_ISSUES=" + otherIssue}, needJQ: true,
			want: []string{"list", "create+assignee"}},
		{name: "open bot issue", env: []string{"STUB_ISSUES=" + botIssue}, needJQ: true,
			want: []string{"list", "comment"}},
		{name: "assignee rejected", env: []string{"STUB_ISSUES=[]", "STUB_REJECT_ASSIGNEE=1"}, needJQ: true,
			want: []string{"list", "create+assignee", "create"}},
		{name: "list error", env: []string{"STUB_LIST_FAIL=1"}, wantErr: true,
			want: []string{"list"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := exec.LookPath("jq"); err != nil && tt.needJQ {
				t.Skip("jq not found")
			}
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
				if slices.Contains(args, "--assignee") {
					call += "+assignee"
				}
				got = append(got, call)

				switch args[1] {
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
					if slices.Contains(args, "--assignee") && flagValue(args, "--assignee") != "o" {
						t.Errorf("assignee: got %q, want o", flagValue(args, "--assignee"))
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
