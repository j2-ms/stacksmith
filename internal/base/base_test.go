package base

import "testing"

func TestNarrowConfig(t *testing.T) {
	good := "server: admin.mydomain.test\nadminIPs: [100.100.100.1]\nemail: admin@mydomain.test\n"
	if _, err := parse([]byte(good), "server"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{good + "command: id\n", good + "---\n{}", good + "agentIPs: [0.0.0.0/0]", "server: a@b.net", "server: localhost"} {
		if _, err := parse([]byte(bad), "server"); err == nil {
			t.Fatal("unsafe bootstrap accepted")
		}
	}
}
