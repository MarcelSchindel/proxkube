package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MarcelSchindel/proxkube/configs"
)

// A setting that nobody reads looks fine in the editor and does nothing.
func TestEverySettingIsUsedAndDocumented(t *testing.T) {
	var code strings.Builder
	for _, dir := range []string{".", "../../internal"} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || filepath.Base(p) == "config_schema.go" {
				return err
			}
			b, err := os.ReadFile(p)
			code.Write(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, sec := range configGroups {
		for _, f := range sec.Fields {
			if !strings.Contains(code.String(), f.Key) {
				t.Errorf("%s can be set, but nothing reads it", f.Key)
			}
			if !regexp.MustCompile(`(?m)^#? ?` + f.Key + `=`).MatchString(string(configs.Example)) {
				t.Errorf("%s is missing in configs/proxkube.env.example", f.Key)
			}
		}
	}
}

func TestEveryCommandIsInHelpAndCompletion(t *testing.T) {
	bash, zsh, fish := withCommands(bashCompletionScript), withCommands(zshCompletionScript), withCommands(fishCompletionScript)
	for name := range cmdRegistry {
		if name == "cert-renew" || name == "setup" { // aliases
			continue
		}
		if !regexp.MustCompile(`(?m)^  ` + name + `\s`).MatchString(helpText) {
			t.Errorf("%s is missing in the help", name)
		}
		if !strings.Contains(zsh, "'"+name+":") || !strings.Contains(fish, " -a "+name+" -d '") || !regexp.MustCompile(`top_cmds="[^"]*\b`+name+`\b`).MatchString(bash) {
			t.Errorf("%s is missing in the completion", name)
		}
	}
	if s := bash + zsh + fish; strings.Contains(s, "@@") {
		t.Error("a placeholder is left")
	}
}
