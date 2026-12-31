package base

import (
	"strings"
	"testing"
)

func TestStandaloneFilterReviewExplainsActivation(t *testing.T) {
	for _, existing := range []bool{true, false} {
		c := Change{Target: "filter", FilterExisting: existing}
		c.describeStandaloneFilter()
		lines := strings.Join(c.Impact.Review(), " ")
		if len(c.Impact.Result()) != 0 || !strings.Contains(lines, filterSocket) || !strings.Contains(lines, "keep their mounts") ||
			strings.Contains(lines, "may start") != existing || strings.Contains(lines, "at boot") == existing {
			t.Fatal(existing, lines)
		}
	}
}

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
