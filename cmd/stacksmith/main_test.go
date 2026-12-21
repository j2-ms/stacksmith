package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestInvalidCommandsFailClosed(t *testing.T) {
	for _, args := range []string{"apply", "apply --plan bad", "plan apply", "--host a --fleet status", "plan", "adopt --yes", "init --dryrun", "catalog bad", "--component", "plan rollout approve:a", "rollout approve:a --plan", "rollout --component approve:a", "--host a --host b status", "--inventory fleet.yml apply", "--plan status", "doctor op@target --fleet"} {
		var out, stderr bytes.Buffer
		if code := execute(context.Background(), append(strings.Fields(args), "--json"), &out, &stderr); code != 1 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), "operation.failed") || stderr.Len() != 0 {
			t.Errorf("%q code=%d out=%s", args, code, out.String())
		}
	}
}
func TestNoImplicitApply(t *testing.T) {
	x, e := parse([]string{"plan", "adopt", "--component", "maintenance", "--json"})
	if e != nil || !x.asJSON || x.id != "" || strings.Join(x.args, " ") != "plan adopt maintenance" {
		t.Fatal(x, e)
	}
}
func TestEscapeControl(t *testing.T) {
	if clean("a\x1bb\rc\nd\u009b") != "abcd" {
		t.Fatal("terminal control characters")
	}
}

func TestGuidedMenus(t *testing.T) {
	for _, tc := range []struct {
		workstation bool
		choice      string
		want        int
	}{
		{true, "6", 0}, {true, "1\n--fleet", 1}, {true, "2\n", 1}, {false, "9", 0}, {false, "8\ntypo", 1},
	} {
		var out, err bytes.Buffer
		code := menu(context.Background(), strings.NewReader(tc.choice+"\n"), &out, &err, tc.workstation, nil)
		if code != tc.want || !strings.Contains(out.String(), "Stacksmith") {
			t.Fatal(tc, code, out.String())
		}
	}
}
