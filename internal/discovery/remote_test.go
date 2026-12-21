package discovery

import (
	"context"
	"strings"
	"testing"
)

func TestSSHInspection(t *testing.T) {
	for _, input := range []string{"-oProxyCommand=x", "ops@a;id", "root@node.local\n", "foo bar", "@foo", "host:23"} {
		if sshName.MatchString(input) {
			t.Fatal(input)
		}
	}
	ctx := context.Background()
	for _, input := range []string{"", `{"host":"bad host","os":"linux","arch":"amd64"}`} {
		if _, err := decodeObservation(ctx, []byte(input)); err == nil {
			t.Fatal(input)
		}
	}
	s, e := decodeObservation(ctx, []byte(`{"host":"spark","arch":"x86_64","os":"linux","absent":true,"containers":[]}`))
	if e != nil || !s.Docker || s.Role != "unknown" || !hasIssue(s, "remote.credentials-unverified") {
		t.Fatal(s, e)
	}
	s, e = decodeObservation(ctx, []byte(`{"host":"spark","arch":"x86_64","os":"linux","absent":true}`))
	if e != nil || s.Docker || !hasIssue(s, "docker.list-incomplete") {
		t.Fatal(s, e)
	}
	for _, k := range []string{".Config.Env", ".Config.Cmd", "docker exec", "sudo ", ".State.Health.Log"} {
		if strings.Contains(string(remoteProbe), k) {
			t.Fatalf("unexpected remote data request %s", k)
		}
	}
}
