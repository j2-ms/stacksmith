package base

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/j2-ms/stacksmith/internal/plan"
)

func TestFirstPasswordIsEphemeralAndBoundToOneServerPlan(t *testing.T) {
	p := plan.Plan{ID: strings.Repeat("a", 64), Request: plan.Request{Action: "init", Target: "server"}}
	value := []byte("Temporary.Fixture!12345")
	defer clear(value)
	ctx, err := WithFirstPassword(t.Context(), p.ID, value)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"server", "combined", "filter", "join"} {
		test := p
		test.Request.Target = role
		ok, err := FirstPasswordFor(ctx, test)
		want := role == "server" || role == "combined"
		if ok != want || (err == nil) != want {
			t.Fatal("incorrect password scope", role)
		}
	}
	if !bytes.Equal(value, bootstrapPassword(ctx)) || checkSeparatePassword(ctx, string(value)+"\n") == nil ||
		checkSeparatePassword(ctx, "another-private-credential") != nil {
		t.Fatal("the mounted password must be exactly the private answer and separate from the DNS credential")
	}
	if ok, err := FirstPasswordFor(t.Context(), p); ok || err != nil {
		t.Fatal("automation has no interactive password")
	}
	if a, b := bootstrapPassword(t.Context()), bootstrapPassword(t.Context()); len(a) != 64 || bytes.Equal(a, b) || bytes.Equal(a, value) {
		t.Fatal("explicit apply must still generate a fresh bootstrap password")
	}
	other := p
	other.ID = strings.Repeat("b", 64)
	if ok, err := FirstPasswordFor(ctx, other); ok || err == nil {
		t.Fatal("password crossed plans")
	}
	data, err := json.Marshal([]any{p, ctx.Value(passwordKey{})})
	if err != nil || bytes.Contains(data, value) {
		t.Fatal("temporary password escaped in JSON")
	}
	clear(value)
	if ok, err := FirstPasswordFor(ctx, p); ok || err == nil {
		t.Fatal("a cleared answer must not select a generated substitute")
	}
}

func TestFirstPasswordIsNeverTruncatedOrReported(t *testing.T) {
	id := strings.Repeat("b", 64)
	valid := "Synthetic.Fixture123"
	for _, bad := range []string{valid[:19], strings.Repeat("a", 24), strings.Repeat("abc123", 8),
		" " + valid, valid + " ", valid + "\r", valid + "\x00", valid + "\n", valid + "\t", valid + "é", valid + strings.Repeat("X", 45)} {
		ctx, err := WithFirstPassword(t.Context(), id, []byte(bad))
		if ctx != nil || !errors.Is(err, ErrFirstPassword) || strings.Contains(err.Error(), bad) {
			t.Fatal("invalid temporary password accepted or disclosed")
		}
	}
	for _, good := range []string{valid, valid + strings.Repeat("!", 44)} {
		if _, err := WithFirstPassword(t.Context(), id, []byte(good)); err != nil {
			t.Fatal("valid generated password rejected")
		}
	}
}
