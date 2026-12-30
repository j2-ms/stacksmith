package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Run the actual workflow guards with real Bash and jq, and no GitHub credentials.
// No API operation escapes the fixture. Record attempted release writes locally.
const apiFixture = `
gh() {
  if [[ "$1 $2" == "release create" ]]; then
    printf '%s\n' "$@" > create
    return
  fi
  if [[ "$*" == "api --method PATCH repos/j2-ms/stacksmith/releases/43 -F prerelease=false -f make_latest=true" ]]; then
    echo PATCH >> writes
    [[ "$INTERRUPT" != yes ]] || return 1
    echo "$PROMOTED"
    return
  fi
  if [[ $# == 3 && $1 == api && $2 == --paginate && $3 == "repos/j2-ms/stacksmith/releases?per_page=100" ]]; then
    echo "$RELEASES"
    return
  fi
  [[ $# == 2 && $1 == api ]] || return 1
  case "$2" in
    repos/j2-ms/stacksmith/releases/latest)
      if [[ -e writes ]]; then echo "$AFTER"; else echo "$LATEST"; fi ;;
    repos/j2-ms/stacksmith/releases/43) echo "$CANDIDATE" ;;
    "repos/j2-ms/stacksmith/contents/scripts/candidate.py?ref=v0.6.0") echo "$SUPPORT" ;;
    "repos/j2-ms/stacksmith/contents/.github/trial-base?ref=$GITHUB_SHA") echo "$BASE" ;;
    repos/j2-ms/stacksmith/git/ref/tags/v0.6.0) echo "$PREVIOUS" ;;
    "repos/j2-ms/stacksmith/actions/workflows/ci.yml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1") echo "$RUNS" ;;
    repos/j2-ms/stacksmith/branches/main) echo "$MAIN" ;;
    "repos/j2-ms/stacksmith/git/matching-refs/heads/$GITHUB_REF_NAME") echo "$BRANCHES" ;;
    "repos/j2-ms/stacksmith/git/ref/tags/$GITHUB_REF_NAME") echo "$REF" ;;
    repos/j2-ms/stacksmith/git/ref/tags/*) echo "$2" >> unexpected-ref; return 1 ;;
    "repos/j2-ms/stacksmith/git/tags/$ANNOTATION") echo "$TAG" ;;
    *) return 1 ;;
  esac
}
`

type workflowJob struct {
	If                        string
	Needs                     any
	Permissions, Env, Outputs map[string]string
	Steps                     []struct {
		ID, Run, Uses string
		Env           map[string]string
	}
}

func releaseJobs(t *testing.T) map[string]workflowJob {
	t.Helper()
	data, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On   map[string]any
		Jobs map[string]workflowJob
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if len(workflow.On) != 1 || workflow.On["workflow_dispatch"] == nil {
		t.Fatal("publication must require manual dispatch")
	}
	return workflow.Jobs
}

func TestReleaseWorkflow(t *testing.T) {
	jobs := releaseJobs(t)
	build := jobs["build"]
	if len(build.Steps) < 2 || build.Steps[0].ID != "authorize" || build.Steps[1].ID != "target" ||
		build.Steps[0].Env["COMMIT"] != "${{ inputs.reviewed_commit }}" ||
		build.Steps[0].Env["CONSENT"] != "${{ inputs.publish }}" ||
		build.Outputs["tag_sha"] != "${{ steps.target.outputs.tag_sha }}" {
		t.Fatal("build must check the request and pin the tag before checkout")
	}
	for job, operation := range map[string]string{"sign": "sign-blob", "publish": "gh release create"} {
		j := jobs[job]
		guarded := false
		for i, step := range j.Steps {
			if strings.Contains(step.Run, operation) {
				guarded = i > 0 && j.Steps[i-1].Run == build.Steps[1].Run
				break
			}
		}
		if !guarded || j.Env["PINNED_TAG_SHA"] != "${{ needs.build.outputs.tag_sha }}" {
			t.Fatalf("%s must recheck the pinned tag before %s", job, operation)
		}
	}
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s required to exercise workflow scripts", tool)
		}
	}

	if len(build.Steps) < 4 || build.Steps[3].ID != "launcher" {
		t.Fatal("verify the pinned launcher after checkout and before building")
	}
	for _, outcome := range []string{"match", "changed", "unavailable", "transfer error", "stable with declaration", "candidate", "stale declaration"} {
		t.Run("launcher/"+outcome, func(t *testing.T) {
			const fixture = `
bash() {
  [[ "$*" == "-p scripts/start --resolve" ]] || return 1
  echo "v0.6.0 stable"
}
curl() {
  [[ ${!#} == https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start ]] || return 1
  case "$OUTCOME" in
    match|candidate|"stale declaration"|"stable with declaration") cat scripts/start ;;
    changed) echo "different launcher" ;;
    unavailable) return 22 ;;
    "transfer error") cat scripts/start; return 18 ;;
  esac
}
`
			cmd := exec.CommandContext(t.Context(), "bash", "-p", "-c", fixture+build.Steps[3].Run)
			cmd.Dir = t.TempDir()
			for _, path := range []string{"README.md", "scripts/start"} {
				content, err := os.ReadFile(filepath.Join("..", path))
				if err != nil {
					t.Fatal(err)
				}
				dest := filepath.Join(cmd.Dir, path)
				if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dest, content, 0600); err != nil {
					t.Fatal(err)
				}
			}
			operation := "stable"
			if outcome == "candidate" || outcome == "stale declaration" || outcome == "stable with declaration" {
				if outcome != "stable with declaration" {
					operation = "candidate"
				}
				tag := "v0.6.0"
				if outcome == "stale declaration" {
					tag = "v0.5.0"
				}
				if err := os.Mkdir(filepath.Join(cmd.Dir, ".github"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cmd.Dir, ".github", "trial-base"), []byte(tag+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "OUTCOME=" + outcome, "OPERATION=" + operation}
			if out, err := cmd.CombinedOutput(); (err == nil) != (outcome == "match" || outcome == "candidate") {
				t.Fatalf("unexpected launcher result %v, output %s", err, out)
			}
		})
	}

	const commit = "0123456789012345678901234567890123456789"
	const annotation = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const other = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const runs = `{"workflow_runs":[{"head_sha":"` + commit + `","head_branch":"main","event":"push","status":"completed","conclusion":"success"}]}`
	const ref = `{"ref":"refs/tags/v0.1.0","object":{"type":"commit","sha":"` + commit + `"}}`
	const annotated = `{"ref":"refs/tags/v0.1.0","object":{"type":"tag","sha":"` + annotation + `"}}`
	const tag = `{"tag":"v0.1.0","sha":"` + annotation + `","verification":{"verified":true},"object":{"type":"commit","sha":"` + commit + `"}}`
	check := func(name, job, want string, changes ...string) {
		t.Run(name, func(t *testing.T) {
			script := build.Steps[1].Run
			if job == "build" {
				script = build.Steps[0].Run + "\n" + script
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-c", apiFixture+script)
			cmd.Dir = t.TempDir()
			cmd.Env = append([]string{
				"PATH=" + os.Getenv("PATH"), "GITHUB_REPOSITORY=j2-ms/stacksmith", "GITHUB_JOB=" + job,
				"GITHUB_REF_NAME=v0.1.0", "GITHUB_REF=refs/tags/v0.1.0", "GITHUB_SHA=" + commit,
				"GITHUB_OUTPUT=output", "COMMIT=" + commit, "CONSENT=publish v0.1.0 with public Sigstore metadata",
				"OPERATION=stable", "INVENTORY=",
				"RUNS=" + runs, "REF=" + ref, "TAG=" + tag, "ANNOTATION=" + annotation,
				`MAIN={"commit":{"sha":"` + commit + `"}}`, "BRANCHES=[]", "RELEASES=[]",
			}, changes...)
			out, err := cmd.CombinedOutput()
			if (err == nil) != (want != "") {
				t.Fatalf("unexpected workflow result %v, output %s", err, out)
			}
			if job == "build" && want != "" {
				pin, err := os.ReadFile(filepath.Join(cmd.Dir, "output"))
				if err != nil || strings.TrimSpace(string(pin)) != "tag_sha="+want {
					t.Fatalf("unexpected pin %q, %v", pin, err)
				}
			}
		})
	}
	check("lightweight", "build", commit, `BRANCHES=[{"ref":"refs/heads/v0.1.01"}]`, `RELEASES=[{"tag_name":"v0.1.01","draft":true}]`)
	check("signed", "build", annotation, "REF="+annotated)
	check("existing release on later page", "build", "", `RELEASES=[] [{"tag_name":"v0.1.0","draft":false,"prerelease":true}]`)
	check("missing release channel", "build", "", `RELEASES=[{"tag_name":"v0.0.9","draft":false}]`)
	check("invalid stable version", "build", "", `RELEASES=[{"tag_name":"v0.1.01","draft":false,"prerelease":false}]`)
	// Stable publication must advance past every full release, including
	// releases on later pages. A preview does not reserve a maintenance line.
	for _, job := range []string{"build", "sign", "publish"} {
		checkStable := func(name, want, releases string) {
			check(job+"/"+name, job, want, "GITHUB_REF_NAME=v0.6.10", "GITHUB_REF=refs/tags/v0.6.10",
				"CONSENT=publish v0.6.10 with public Sigstore metadata", "PINNED_TAG_SHA="+commit,
				"REF="+strings.ReplaceAll(ref, "v0.1.0", "v0.6.10"), "RELEASES="+releases)
		}
		const previous = `[{"tag_name":"v0.6.9","draft":false,"prerelease":false}] `
		checkStable("maintenance below preview", commit, previous+`[{"tag_name":"v0.7.0","draft":false,"prerelease":true}]`)
		checkStable("newer stable on later page", "", previous+`[{"tag_name":"v0.7.0","draft":false,"prerelease":false}]`)
	}
	check("missing release list", "build", "", "RELEASES=")
	check("invalid release list", "build", "", "RELEASES=null")
	check("release without a tag name", "build", "", `RELEASES=[{"draft":true}]`)
	check("prerelease", "build", "", "GITHUB_REF_NAME=v0.1.0-rc.1", "GITHUB_REF=refs/tags/v0.1.0-rc.1",
		"CONSENT=publish v0.1.0-rc.1 with public Sigstore metadata", "REF="+strings.ReplaceAll(ref, "v0.1.0", "v0.1.0-rc.1"))
	check("different approval", "build", "", "COMMIT="+other)
	check("short approval", "build", "", "COMMIT="+commit[:7])
	check("wrong consent", "build", "", "CONSENT=publish v0.1.1 with public Sigstore metadata")
	check("branch dispatch", "build", "", "GITHUB_REF=refs/heads/v0.1.0")
	check("ambiguous ref", "build", "", `BRANCHES=[{"ref":"refs/heads/v0.1.0"}]`)
	check("no CI", "build", "", `RUNS={"workflow_runs":[]}`)
	check("wrong CI commit", "build", "", "RUNS="+strings.ReplaceAll(runs, commit, other))
	check("PR CI", "build", "", "RUNS="+strings.ReplaceAll(runs, "push", "pull_request"))
	check("failed CI", "build", "", "RUNS="+strings.ReplaceAll(runs, "success", "failure"))
	check("unfinished CI", "build", "", "RUNS="+strings.ReplaceAll(runs, "completed", "in_progress"))
	check("wrong ref name", "build", "", "REF="+strings.ReplaceAll(ref, "v0.1.0", "v0.1.1"))
	check("different target", "build", "", "REF="+strings.ReplaceAll(ref, commit, other))
	check("unexpected type", "build", "", "REF="+strings.ReplaceAll(ref, "commit", "tree"))
	check("unsigned annotation", "build", "", "REF="+annotated, "TAG="+strings.ReplaceAll(tag, "true", "false"))
	check("wrong annotated commit", "build", "", "REF="+annotated, "TAG="+strings.ReplaceAll(tag, commit, other))
	check("wrong annotation name", "build", "", "REF="+annotated, "TAG="+strings.ReplaceAll(tag, "v0.1.0", "v0.1.1"))
	for _, job := range []string{"sign", "publish"} {
		check(job+"/unchanged", job, commit, "PINNED_TAG_SHA="+commit)
		check(job+"/unchanged annotation", job, annotation, "PINNED_TAG_SHA="+annotation, "REF="+annotated)
		check(job+"/existing release", job, "", "PINNED_TAG_SHA="+commit, `RELEASES=[{"tag_name":"v0.1.0"}]`)
		check(job+"/visible draft", job, "", "PINNED_TAG_SHA="+commit, `RELEASES=[{"tag_name":"v0.1.0","draft":true}]`)
		check(job+"/replaced tag at same commit", job, "", "PINNED_TAG_SHA="+commit, "REF="+annotated)
		check(job+"/moved tag", job, "", "PINNED_TAG_SHA="+commit, "REF="+strings.ReplaceAll(ref, commit, other))
		check(job+"/missing pin", job, "", "PINNED_TAG_SHA=")
		check(job+"/missing tag", job, "", "PINNED_TAG_SHA="+commit, "REF=null")
		check(job+"/main moved", job, "", "PINNED_TAG_SHA="+commit, `MAIN={"commit":{"sha":"`+other+`"}}`)
	}
}
