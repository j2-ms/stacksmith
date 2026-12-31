package tests

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// These conditions use only boolean operators and exact comparisons of known
// values. Evaluate that subset as Go constants, without executing any scripts.
func TestReleaseJobConditions(t *testing.T) {
	jobs := releaseJobs(t)
	const repo = "j2-ms/stacksmith"
	for _, tc := range []struct {
		job, operation, previous string
		want                     bool
	}{
		{"build", "stable", "", true},
		{"build", "candidate", "", true},
		{"build", "promote", "", false},
		{"verify", "stable", "success", false},
		{"verify", "candidate", "success", true},
		{"verify", "candidate", "failure", false},
		{"verify", "candidate", "skipped", false},
		{"verify", "promote", "skipped", true},
		{"verify", "promote", "success", false},
		{"verify", "promote", "failure", false},
		{"promote", "candidate", "success", false},
		{"promote", "stable", "success", false},
		{"promote", "promote", "skipped", false},
		{"promote", "promote", "failure", false},
		{"promote", "promote", "success", true},
	} {
		job := jobs[tc.job]
		for _, source := range []struct {
			repo, ref string
			cancelled bool
		}{{repo, "tag", false}, {"other/fork", "tag", false}, {repo, "branch", false}, {repo, "tag", true}} {
			// Build uses Actions' implicit success condition.
			if tc.job == "build" && source.cancelled {
				continue
			}
			expr := strings.NewReplacer(
				"'", `"`, "github.repository", strconv.Quote(source.repo),
				"github.ref_type", strconv.Quote(source.ref), "inputs.operation", strconv.Quote(tc.operation),
				"needs."+fmt.Sprint(job.Needs)+".result", strconv.Quote(tc.previous),
				"cancelled()", strconv.FormatBool(source.cancelled),
			).Replace(job.If)
			want := tc.want && source.repo == repo && source.ref == "tag" && !source.cancelled
			got, err := types.Eval(token.NewFileSet(), nil, token.NoPos, expr)
			if err != nil || got.Value == nil || got.Value.ExactString() != strconv.FormatBool(want) {
				t.Errorf("%s condition %q = %v (%v), want %t", tc.job, expr, got.Value, err, want)
			}
		}
	}
}

// The release fixtures exercise the real resolver and signature policy separately.
// Here the verifier's output and GitHub responses are independent so we can change
// either one between verification and the sole allowed API write.
const verifierFixture = `
bash() {
  if [[ "$*" == "scripts/build-installer" ]]; then
    cat scripts/expected-installer
    return
  fi
  [[ "$1 $2" == "-p scripts/start" ]] || return 1
  case "$3" in
    --download-all)
      [[ "$4 $5 $6" == "$GITHUB_REF_NAME $GITHUB_SHA ./assets" && "$SIGNATURES" == valid ]] || return 1
      cp -r signed assets
      if [[ "$CHANGED" == yes ]]; then echo changed >> assets/LICENSE.sigstore.json; fi
      ;;
    --resolve) echo "stable checked" ;;
    *) return 1 ;;
  esac
}
python3() {
  [[ "$*" == "-ISB scripts/candidate.py --resolve $GITHUB_REF_NAME ./assets" &&
     "$(cat)" == "stable checked" && -f assets/install.sh ]] || return 1
  echo "$RECORD"
}
sleep() {
  [[ "$1" == 2 || "$1" == 4 || "$1" == 8 ]] || return 1
  AFTER=${AFTER_WAIT:-$AFTER}
}
`

func TestCandidatePromotion(t *testing.T) {
	jobs := releaseJobs(t)
	verify, promote := jobs["verify"], jobs["promote"]
	if verify.Needs != "publish" ||
		verify.Permissions["contents"] != "read" || verify.Permissions["id-token"] != "" ||
		promote.Needs != "verify" ||
		promote.Permissions["contents"] != "write" || promote.Permissions["id-token"] != "" ||
		promote.Env["PINNED_TAG_SHA"] != "${{ needs.verify.outputs.tag_sha }}" ||
		len(promote.Steps) != 3 || promote.Steps[2].Env["MANIFEST"] != "${{ needs.verify.outputs.manifest }}" {
		t.Fatal("promotion must skip rebuilding and signing, then check the read-only verification result")
	}
	for _, job := range []workflowJob{verify, promote} {
		if len(job.Steps) < 2 || job.Steps[0].Run != jobs["build"].Steps[0].Run ||
			job.Steps[1].Run != jobs["build"].Steps[1].Run {
			t.Fatal("repeat approval, CI, tag and main checks in each job")
		}
		for _, step := range job.Steps {
			if strings.Contains(step.Run, "go build") || strings.Contains(step.Run, "sign-blob") ||
				strings.Contains(step.Run, "release create") || strings.Contains(step.Run, "release upload") {
				t.Fatal("promotion must preserve every candidate file and signature")
			}
		}
	}
	for _, name := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s required for offline workflow checks", name)
		}
	}
	const tag = "v0.7.0"
	const commit = "0123456789012345678901234567890123456789"
	const stable = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const latest = `{"id":42,"tag_name":"v0.6.0","draft":false,"prerelease":false,"immutable":true}`
	const listing = `{"tag_name":"v0.7.0","draft":false,"prerelease":true,"immutable":true}`
	const published = "[" + latest + "," + listing + "]"
	const timestamp = "2026-01-02T03:04:05Z"
	const consent = "publish candidate " + tag + " with public Sigstore metadata (immutable releases confirmed)"
	encode := func(v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	var files, assets []map[string]any
	for _, name := range []string{"LICENSE", "NOTICE", "SHA256SUMS", "install.sh", "stacksmith-linux-amd64", "stacksmith-linux-arm64"} {
		for _, filename := range []string{name, name + ".sigstore.json"} {
			digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(filename)))
			id := 100 + len(files)
			files = append(files, map[string]any{"id": id, "name": filename, "digest": digest, "size": len(filename)})
			assets = append(assets, map[string]any{"id": id, "name": filename, "digest": digest, "size": len(filename), "state": "uploaded"})
		}
	}
	record := encode(map[string]any{
		"tag": tag, "commit": commit, "tagObject": commit, "releaseID": 43, "assets": files, "publishedAt": timestamp,
		"stable": "v0.6.0", "stableTagObject": stable, "stableCommit": stable, "stableReleaseID": 42,
	})
	checksum := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s+"\n"))) }
	inventory := checksum(record)
	candidate := encode(map[string]any{
		"id": 43, "tag_name": tag, "target_commitish": "main", "published_at": timestamp,
		"draft": false, "prerelease": true, "immutable": true, "assets": assets,
	})
	promoted := strings.Replace(candidate, `"prerelease":true`, `"prerelease":false`, 1)
	env := []string{
		"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=.", "GITHUB_REPOSITORY=j2-ms/stacksmith",
		"GITHUB_REF_NAME=" + tag, "GITHUB_REF=refs/tags/" + tag, "GITHUB_SHA=" + commit, "COMMIT=" + commit,
		"GITHUB_OUTPUT=output", "PINNED_TAG_SHA=" + commit, "TAG_OBJECT=" + commit, "PUBLISHED_TAG=" + commit, "BRANCHES=[]",
		`REF={"ref":"refs/tags/v0.7.0","object":{"type":"commit","sha":"` + commit + `"}}`,
		`PREVIOUS={"ref":"refs/tags/v0.6.0","object":{"sha":"` + stable + `"}}`,
		`MAIN={"commit":{"sha":"` + commit + `"}}`,
		`RUNS={"workflow_runs":[{"head_sha":"` + commit + `","head_branch":"main","event":"push","status":"completed","conclusion":"success"}]}`,
		`SUPPORT={"type":"file","path":"scripts/candidate.py","size":123}`,
		`BASE={"type":"file","path":".github/trial-base","encoding":"base64","content":"djAuNi4wCg=="}`,
		"RELEASES=" + published, "LATEST=" + latest, "CANDIDATE=" + candidate, "AFTER=" + promoted, "PROMOTED=" + promoted,
		"MANIFEST=" + record, "RECORD=" + record, "SIGNATURES=valid", "INTERRUPT=no", "CHANGED=no",
		"OPERATION=promote", "CONSENT=promote " + tag + " to stable", "INVENTORY=" + inventory,
	}
	run := func(name, job string, success, write bool, changes ...string) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			script := apiFixture + verifierFixture + "\n"
			if job == "publish" || job == "build" {
				changes = append([]string{"OPERATION=candidate", "CONSENT=" + consent, "INVENTORY=", "RELEASES=[" + latest + "]"}, changes...)
			}
			for _, step := range jobs[job].Steps {
				switch step.ID {
				case "authorize", "target", "inventory", "promote", "create":
					script += step.Run + "\n"
				}
			}
			const setup = `
set -euo pipefail
mkdir scripts signed
for file in LICENSE NOTICE SHA256SUMS install.sh stacksmith-linux-amd64 stacksmith-linux-arm64; do
  printf '%s' "$file" > "signed/$file"
  printf '%s' "$file.sigstore.json" > "signed/$file.sigstore.json"
done
cp signed/install.sh scripts/expected-installer
cp signed/{LICENSE,NOTICE,stacksmith-linux-amd64,stacksmith-linux-arm64} .
sha256sum stacksmith-linux-amd64 stacksmith-linux-arm64 > SHA256SUMS
`
			cmd := exec.CommandContext(t.Context(), "bash", "-p", "-s")
			cmd.Stdin = strings.NewReader(setup + script)
			cmd.Dir = dir
			cmd.Env = append(append(env[:len(env):len(env)], "GITHUB_JOB="+job), changes...)
			out, err := cmd.CombinedOutput()
			if (err == nil) != success {
				t.Fatalf("unexpected result %v, output %s", err, out)
			}
			writes, _ := os.ReadFile(filepath.Join(dir, "writes"))
			if write && string(writes) != "PATCH\n" || !write && len(writes) != 0 {
				t.Fatalf("unexpected promotion requests %q", writes)
			}
			if unknown, _ := os.ReadFile(filepath.Join(dir, "unexpected-ref")); len(unknown) != 0 {
				t.Fatalf("unexpected tag lookup %q", unknown)
			}
			create, _ := os.ReadFile(filepath.Join(dir, "create"))
			if job == "publish" && success {
				for _, flag := range []string{"--verify-tag", "--prerelease", "--latest=false"} {
					if !strings.Contains(string(create), "\n"+flag+"\n") {
						t.Errorf("missing %s", flag)
					}
				}
			} else if len(create) != 0 {
				t.Fatal("unexpected publication")
			}
			if job == "verify" && success {
				out, err := os.ReadFile(filepath.Join(dir, "output"))
				if err != nil || !strings.Contains(string(out), "manifest="+record+"\n") {
					t.Fatal("verification did not bind the complete inventory")
				}
			}
		})
	}
	run("candidate approved", "build", true, false)
	run("never latest", "publish", true, false)
	run("stable consent", "build", false, false, "CONSENT=publish "+tag+" with public Sigstore metadata")
	run("immutability not confirmed", "build", false, false, "CONSENT=publish candidate "+tag+" with public Sigstore metadata")
	run("mutable rollback release", "build", false, false, "LATEST="+strings.Replace(latest, "true", "false", 1))
	run("support missing", "build", false, false, "SUPPORT={}")
	run("rollback unknown", "build", false, false, "BASE={}")
	run("verify after publishing", "verify", true, false, "OPERATION=candidate", "CONSENT="+consent, "INVENTORY=")
	run("independent approval", "verify", true, false)
	run("no authorization to promote", "verify", false, false, "CONSENT="+consent)
	run("different approval", "verify", false, false, "INVENTORY="+strings.Repeat("1", 64))
	run("failed signature", "verify", false, false, "SIGNATURES=invalid")
	run("same files", "promote", true, true)
	run("different approval before patch", "promote", false, false, "INVENTORY="+strings.Repeat("1", 64))
	invalid := strings.Replace(record, "v0.6.0", "v0.06.0", 1)
	run("invalid stable tag", "promote", false, false, "MANIFEST="+invalid, "INVENTORY="+checksum(invalid))
	other := strings.Replace(latest, `"id":42`, `"id":77`, 1)
	run("stable release ID changed", "promote", false, false, "LATEST="+other)
	run("stable tag moved", "promote", false, false, `PREVIOUS={"ref":"refs/tags/v0.6.0","object":{"sha":"`+commit+`"}}`)
	run("interrupted after patch", "promote", false, true, "INTERRUPT=yes")
	run("latest still stale", "promote", false, true, "AFTER="+latest)
	run("latest briefly stale", "promote", true, true, "AFTER="+latest, "AFTER_WAIT="+promoted)
	run("unrelated latest", "promote", false, true, "AFTER="+other, "AFTER_WAIT="+promoted)
	run("withdrawn", "promote", false, false, "RELEASES=["+latest+"]")
	run("already stable", "promote", false, false, "RELEASES=["+latest+","+promoted+"]")
	run("different signed download", "verify", false, false, "OPERATION=candidate", "CONSENT="+consent, "INVENTORY=", "CHANGED=yes")
	run("postpublication tag drift", "verify", false, false, "OPERATION=candidate", "CONSENT="+consent, "INVENTORY=", "PUBLISHED_TAG="+stable)
	run("newer stable", "promote", false, false, "RELEASES="+published+` [{"tag_name":"v0.8.0","draft":false,"prerelease":false}]`)
	run("superseding trial", "promote", false, false, "RELEASES="+published+` [{"tag_name":"v0.10.0","draft":false,"prerelease":true}]`)
	run("main advanced", "promote", false, false, `MAIN={"commit":{"sha":"`+stable+`"}}`)
	run("CI no longer green", "promote", false, false, "RUNS={}")
	run("different release", "promote", false, false, "CANDIDATE="+strings.Replace(candidate, `"id":43`, `"id":44`, 1))
	run("mutable", "promote", false, false, "CANDIDATE="+strings.Replace(candidate, `"immutable":true`, `"immutable":false`, 1))
	run("missing bundle", "promote", false, false, "CANDIDATE="+strings.Replace(candidate, ","+encode(assets[1]), "", 1))
	run("changed bundle digest", "promote", false, false, "CANDIDATE="+strings.Replace(candidate, assets[1]["digest"].(string), assets[3]["digest"].(string), 1))
	run("changed asset ID", "promote", false, false, "CANDIDATE="+strings.Replace(candidate, `"id":100`, `"id":999`, 1))
}
