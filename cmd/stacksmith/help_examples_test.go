package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

// Read the actual example, not the topic's source text. The preview help
// adapts both the action and its arguments. Never dispatch a copied example.
func TestPreviewHelpExamplesParse(t *testing.T) {
	const client = "./Workstation tools/stacksmith"
	replace := strings.NewReplacer("SERVER", "portainer.test", "APP", "portainer", "SNAPSHOT", strings.Repeat("a", 64))
	for name := range topics {
		action, target, _ := strings.Cut(name, " ")
		if !isChange(action) || action == "plan" {
			continue
		}
		scopes := []string{""}
		if action != "upgrade" && action != "uninstall" && name != "update cli" {
			scopes = append(scopes, " --host cedar --inventory private.yml", " --fleet --inventory private.yml")
		}
		for _, scope := range scopes {
			t.Run(name+scope, func(t *testing.T) {
				request, err := parse(strings.Fields("plan " + name + scope + " --help"))
				if err != nil {
					t.Fatal(err)
				}
				prefix, notice := sudoCLI, "This saves a private preview and stops."
				if scope != "" {
					prefix = shellExecutable(client, runtime.GOOS == "windows") + " "
					notice = "No change starts."
				}
				for _, width := range []int{20, 44, 80} {
					var out bytes.Buffer
					p := printer{out: &out, width: width, ascii: true, executable: func() string { return client }}
					if err := p.commandHelp(request); err != nil {
						t.Fatal(err)
					}
					got := out.String()
					_, example, found := strings.Cut(got, "\nExample\n"+prefix)
					line, _, complete := strings.Cut(example, "\n")
					if !found || !complete || !strings.Contains(strings.Join(strings.Fields(got), " "), notice) {
						t.Fatalf("%d columns: missing preview or example in %s", width, got)
					}
					copied, err := parse(strings.Fields(replace.Replace(line)))
					if err != nil {
						t.Fatalf("%d columns: %q: %v", width, line, err)
					}
					cmd, arg := copied.localCommand()
					if len(copied.args) == 0 || copied.args[0] != "plan" || cmd != action ||
						(target != "" || action == "update") && arg != target ||
						copied.host != request.host || copied.all != request.all || copied.inventory != request.inventory {
						t.Fatalf("%d columns: example changed the requested preview: %q", width, line)
					}
				}
			})
		}
	}
}
