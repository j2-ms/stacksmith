package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/catalog"
)

func TestOnlyLocalDiagnosticsLeaveARefusedPreview(t *testing.T) {
	known := errors.New("known local reason")
	reply := func(message string) []byte {
		data, err := json.Marshal(map[string]any{"schemaVersion": 1, "error": map[string]string{"code": "operation.failed", "message": message}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, tc := range []struct {
		data []byte
		want error
	}{
		{reply(known.Error()), known},
		{reply(known.Error() + "\nprivate data"), ErrPreview},
		{reply("private data"), ErrPreview},
		{reply(""), nil}, {[]byte("invalid"), nil},
		{[]byte(`{"schemaVersion":2,"error":{"code":"operation.failed","message":"known local reason"}}`), nil},
		{[]byte(`{"schemaVersion":1,"error":{"code":"other","message":"known local reason"}}`), nil},
	} {
		row := Result{Name: "worker", Role: "agent", Code: 1, Error: "original message"}
		before, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		row.PreviewFailure = previewFailure(tc.data, []error{nil, known})
		after, err := json.Marshal(row)
		if row.PreviewFailure != tc.want || err != nil || string(before) != string(after) {
			t.Fatal("refusal changed", row.PreviewFailure, string(after))
		}
	}
}

func TestNoFleetWideMutation(t *testing.T) {
	for _, args := range [][]string{{"apply", "--plan", "abc"}, {"doctor", "--fleet"}, {"discover", ";sh"}, {"update"}, {"plan", "$(echo)"}} {
		if _, e := Run(context.Background(), Inventory{Hosts: map[string]Host{"a": {Address: "example.invalid"}}}, "", args); e == nil {
			t.Fatalf("allowed %s", args)
		}
	}
}

func TestObservationMatchesFleet(t *testing.T) {
	r := Result{Name: "compute", Role: "agent"}
	for _, tc := range []struct {
		cmd, response string
		code          int
		ok            bool
	}{
		{"discover", `{"schemaVersion":1,"host":"compute","role":"agent","docker":true,"containers":[]}`, 0, true},
		{"status", `{"schemaVersion":1,"host":"compute","role":"unknown","docker":false,"containers":[]}`, 2, true},
		{"status", `{"schemaVersion":1,"host":"elsewhere","role":"agent","docker":true,"containers":[]}`, 0, false},
		{"status", `{"schemaVersion":1,"host":"compute","role":"server","docker":true,"containers":[]}`, 0, false},
		{"status", `{"schemaVersion":1,"host":"compute","role":"agent","docker":true}`, 0, false},
		{"doctor", `{"schemaVersion":1,"host":"compute","findings":[]}`, 0, true},
		{"doctor", `{"schemaVersion":1,"host":"elsewhere","findings":[]}`, 0, false},
		{"verify", `{"schemaVersion":1,"host":"compute"}`, 0, false},
		{"verify", `{"schemaVersion":2,"host":"compute","findings":[]}`, 2, false},
	} {
		r.Code, r.Output, r.Error = tc.code, []byte(tc.response), ""
		r.validateObservation([]string{tc.cmd})
		if (r.Error == "") != tc.ok {
			t.Errorf("%s unexpected handling of %s", tc.cmd, tc.response)
		}
	}
}

func TestBriefObservations(t *testing.T) {
	const complete = `{"schemaVersion":1,"observedAt":"2026-01-01T01:00:00Z","role":"agent","completeDockerInventory":true,"containers":1,"checks":{"passed":{"inventory.docker":1}}}`
	const partial = `{"schemaVersion":1,"observedAt":"2026-01-01T01:00:00Z","role":"unknown","completeDockerInventory":false,"containers":0,"checks":{"unverified":{"inventory.docker":1}}}`
	for _, tc := range []struct {
		response string
		code     int
		ok       bool
	}{
		{complete, 0, true}, {partial, 2, true}, {partial, 0, false},
		{strings.Replace(partial, "unknown", "agent", 1), 2, true},
		{strings.Replace(partial, "unknown", "combined", 1), 2, false},
		{strings.Replace(complete, "agent", "server", 1), 0, false},
		{strings.Replace(complete, "agent", "unknown", 1), 2, false},
		{strings.Replace(complete, `"schemaVersion":1`, `"schemaVersion":2`, 1), 0, false},
		{strings.Replace(complete, `"containers":1`, `"containers":-1`, 1), 0, false},
		{strings.Replace(complete, `"containers":1`, `"containers":null`, 1), 0, false},
		{strings.Replace(complete, `"containers":1,`, "", 1), 0, false},
		{strings.Replace(partial, `"completeDockerInventory":false,`, "", 1), 2, false},
		{strings.Replace(complete, `"inventory.docker":1`, `"inventory.docker":0`, 1), 0, false},
		{strings.Replace(complete, `"inventory.docker":1`, `"inventory.docker":1,"adoption.baseline":-1`, 1), 0, false},
		{strings.Replace(complete, `"passed"`, `"other"`, 1), 0, false},
		{strings.Replace(complete, `"passed"`, `"failed":{"container.health":1},"passed"`, 1), 0, false},
		{strings.Replace(complete, `"passed"`, `"failed":{"container.health":1},"passed"`, 1), 2, true},
		{strings.Replace(complete, `"passed"`, `"failed":{"private.name":1},"passed"`, 1), 2, false},
		{strings.Replace(complete, `"role"`, `"resource":"private","role"`, 1), 0, false},
		{strings.Replace(complete, "2026-01-01T01:00:00Z", "invalid", 1), 0, false},
	} {
		r := Result{Name: "compute", Role: "agent", Code: tc.code, Output: []byte(tc.response)}
		r.validateObservation([]string{"brief"})
		if tc.ok && (r.Code != tc.code || r.Error != "" || !json.Valid(r.Output)) ||
			!tc.ok && (r.Code != 1 || r.Output != nil || r.Error == "" || len(r.Error) > 128 || strings.Contains(r.Error, "private")) {
			t.Errorf("unexpected handling of %s: %+v", tc.response, r)
		}
	}
}

func TestApplicationObservations(t *testing.T) {
	const path = "/var/lib/stacksmith/services/demo/queue"
	p := catalog.Preparation{
		Entry: catalog.Entry{ID: "demo", Name: "Demo", Root: "/srv/catalogue", Access: "private", Backup: "demo",
			ComposePath: "demo/docker-compose.yml", Digest: strings.Repeat("a", 64)},
		Base: "/var/lib/stacksmith/services", Handoff: "/var/lib/stacksmith/services/demo/secrets.env",
		DirectoryVariables: []catalog.DirectoryVariable{{Variable: "DEMO_DIR", Path: path, UID: 1000, GID: 1000}},
		Directories:        []string{path}, Secrets: []string{}, Changes: []string{}, Digest: strings.Repeat("b", 64),
		FileStatus: catalog.FilesVerified, Unchecked: []string{"deployment", "runtimeHealth"},
	}
	data, _ := json.Marshal(p)
	check := func(args []string, response []byte, ok bool) {
		t.Helper()
		r := Result{Name: "compute", Role: "agent", Output: response}
		r.validateObservation(args)
		if ok && (r.Code != 0 || r.Error != "" || !strings.Contains(string(r.Output), `"fileStatus":"verified"`)) ||
			!ok && (r.Code != 1 || r.Output != nil || r.Error == "" || strings.Contains(r.Error, "private")) {
			t.Error(args, string(response), r)
		}
	}
	for _, args := range [][]string{{"verify", "demo"}, {"verify", "--catalog", "/srv/catalogue", "demo"},
		{"verify", "demo", "--catalog", "/other", "--catalog", "/srv/catalogue"}} {
		check(args, data, true)
	}
	for _, args := range [][]string{{"verify", "unrelated"}, {"verify", "demo", "--catalog", "/other"},
		{"verify", "demo", "--catalog"}, {"verify"}, {"secrets", "list", "demo"}} {
		check(args, data, false)
	}
	for _, pair := range [][2]string{
		{"verified", "missing"}, {"verified", "proposed"}, {"DEMO_DIR", "DEMO_DIR=private"},
		{"runtimeHealth", "private"}, {`"changes":[]`, `"changes":["save private file"]`},
		{`"secrets":[]`, `"secrets":["TOKEN=private"]`}, {`"entry":`, `"value":"private","entry":`},
	} {
		check([]string{"verify", "demo"}, []byte(strings.Replace(string(data), pair[0], pair[1], 1)), false)
	}
	// Real v0.2.0 responses lack scope fields but include all planned paths.
	var legacy map[string]any
	if err := json.Unmarshal(data, &legacy); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"directoryVariables", "fileStatus", "unchecked"} {
		delete(legacy, key)
	}
	data, _ = json.Marshal(legacy)
	check([]string{"verify", "demo"}, data, true)
}

func TestApplyReceiptMatchesRequest(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	receipt := []byte(`{"schemaVersion":1,"id":"` + id + `","host":"compute","action":"adopt","status":"applied"}`)
	if !confirmedReceipt(receipt, "compute", id) {
		t.Fatal("matching receipt refused")
	}
	if confirmedReceipt(receipt, "other", id) || confirmedReceipt(receipt, "compute", id+"f") ||
		confirmedReceipt([]byte(`{"host":"compute","id":"`+id+`","status":"started","schemaVersion":1,"action":"adopt"}`), "compute", id) {
		t.Fatal("unconfirmed apply accepted")
	}
}
func TestInventory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.yml")
	for _, host := range []string{"user@machine.example.ts.net", "-oProxyCommand=x", "user@host;ls", "host:9001", "user@bad_host"} {
		if err := os.WriteFile(path, []byte("schemaVersion: 1\nhosts:\n  app:\n    role: agent\n    address: "+host+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		_, e := Read(path)
		if (e == nil) != (host == "user@machine.example.ts.net") {
			t.Fatal(host, e)
		}
	}
}
