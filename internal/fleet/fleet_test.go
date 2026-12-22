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
