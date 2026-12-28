package fleet

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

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
		r.Code = tc.code
		if matchesObservation([]byte(tc.response), r, []string{tc.cmd}) != tc.ok {
			t.Errorf("%s unexpected handling of %s", tc.cmd, tc.response)
		}
	}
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
