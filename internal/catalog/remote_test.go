package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRemoteHandoffMatchesLocalLayout(t *testing.T) {
	root, _ := fixture(t, sample)
	p, err := Describe([]string{root}, "demo", ServiceBase)
	if err != nil {
		t.Fatal(err)
	}
	p.Entry.Root = "/srv/catalogue"
	for _, verify := range []bool{false, true} {
		if verify {
			p.FileStatus = FilesVerified
			p.Digest = strings.Repeat("a", 64)
			p.Unchecked = []string{"deployment", "runtimeHealth", "operatorInputs"}
		}
		data, _ := json.Marshal(p)
		read := func(raw []byte) bool {
			_, ok := ReadRemote(raw, "demo", []string{p.Entry.Root}, verify)
			return ok
		}
		if !read(data) || read([]byte(strings.ReplaceAll(string(data), ServiceBase, "/other/services"))) {
			t.Fatal("unexpected service base validation", verify)
		}
		for name, edit := range map[string]func(*Preparation){
			"repeated capability": func(p *Preparation) { p.Entry.Requires = []string{"db", "db"} },
			"repeated input":      func(p *Preparation) { p.Inputs = []string{"DEMO_HOST", "DEMO_HOST"} },
			"repeated secret":     func(p *Preparation) { p.Secrets[1] = p.Secrets[0] },
			"input as secret":     func(p *Preparation) { p.Inputs[0] = p.Secrets[0] },
			"input as directory":  func(p *Preparation) { p.Inputs[0] = p.DirectoryVariables[0].Variable },
			"repeated path": func(p *Preparation) {
				d := p.DirectoryVariables[0]
				d.Variable = "SECOND_DIR"
				p.DirectoryVariables = append(p.DirectoryVariables, d)
				p.Directories = append(p.Directories, d.Path)
			},
			"repeated directory variable": func(p *Preparation) {
				d := p.DirectoryVariables[0]
				d.Path += "-other"
				p.DirectoryVariables = append(p.DirectoryVariables, d)
				p.Directories = append(p.Directories, d.Path)
			},
		} {
			var changed Preparation
			if err := json.Unmarshal(data, &changed); err != nil {
				t.Fatal(err)
			}
			edit(&changed)
			raw, _ := json.Marshal(changed)
			if read(raw) {
				t.Errorf("accepted %s during verify=%v", name, verify)
			}
		}
	}
}
