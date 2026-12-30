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
// Only the read endpoints used by the release checks are available in the fixture.
const apiFixture = `
gh() {
  if [[ $# == 3 && $1 == api && $2 == --paginate && $3 == "repos/j2-ms/stacksmith/releases?per_page=100" ]]; then
    echo "$RELEASES"
    return
  fi
  [[ $# == 2 && $1 == api ]] || return 1
  case "$2" in
    "repos/j2-ms/stacksmith/actions/workflows/ci.yml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1") echo "$RUNS" ;;
    repos/j2-ms/stacksmith/branches/main) echo "$MAIN" ;;
    "repos/j2-ms/stacksmith/git/matching-refs/heads/$GITHUB_REF_NAME") echo "$BRANCHES" ;;
    "repos/j2-ms/stacksmith/git/ref/tags/$GITHUB_REF_NAME") echo "$REF" ;;
    "repos/j2-ms/stacksmith/git/tags/$ANNOTATION") echo "$TAG" ;;
    *) return 1 ;;
  esac
}
`

func TestReleaseWorkflow(t *testing.T) {
	data, err := os.ReadFile("../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On   map[string]any
		Jobs map[string]struct {
			Env, Outputs map[string]string
			Steps        []struct {
				ID, Run string
				Env     map[string]string
			}
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if len(workflow.On) != 1 || workflow.On["workflow_dispatch"] == nil {
		t.Fatal("publication must require manual dispatch")
	}
	build := workflow.Jobs["build"]
	if len(build.Steps) < 2 || build.Steps[0].ID != "authorize" || build.Steps[1].ID != "target" ||
		build.Steps[0].Env["COMMIT"] != "${{ inputs.reviewed_commit }}" ||
		build.Steps[0].Env["CONSENT"] != "${{ inputs.publish }}" ||
		build.Outputs["tag_sha"] != "${{ steps.target.outputs.tag_sha }}" {
		t.Fatal("build must check the request and pin the tag before checkout")
	}
	for job, operation := range map[string]string{"sign": "sign-blob", "publish": "gh release create"} {
		j := workflow.Jobs[job]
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
	for _, outcome := range []string{"match", "changed", "unavailable", "transfer error"} {
		t.Run("launcher/"+outcome, func(t *testing.T) {
			const fixture = `
curl() {
  [[ ${!#} == https://raw.githubusercontent.com/j2-ms/stacksmith/v0.4.0/scripts/start ]] || return 1
  case "$OUTCOME" in
    match) cat scripts/start ;;
    changed) echo "different launcher" ;;
    unavailable) return 22 ;;
    "transfer error") cat scripts/start; return 18 ;;
  esac
}
`
			cmd := exec.CommandContext(t.Context(), "bash", "-p", "-c", fixture+build.Steps[3].Run)
			cmd.Dir = ".."
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "OUTCOME=" + outcome}
			if out, err := cmd.CombinedOutput(); (err == nil) != (outcome == "match") {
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
	check("lightweight", "build", commit, `BRANCHES=[{"ref":"refs/heads/v0.1.01"}]`, `RELEASES=[{"tag_name":"v0.1.01"}]`)
	check("signed", "build", annotation, "REF="+annotated)
	check("existing release on later page", "build", "", `RELEASES=[{"tag_name":"v0.2.0"}] [{"tag_name":"v0.1.0"}]`)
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
