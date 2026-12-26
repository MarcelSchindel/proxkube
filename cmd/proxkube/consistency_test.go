package main

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

// The app shows the results of both checks in German. It looks them up in
// en.json backwards, a text that is missing there stays English.
func TestCheckResultsAreTranslated(t *testing.T) {
	known := engineTexts(t)
	names := map[string]bool{"Authentik": true, "Velero, ": true, "kube-apiserver": true, "NETWORK_POLICIES_ENABLED=true": true, "? / ?": true}
	literal := regexp.MustCompile(`(?:label|value): *(?:fmt\.Sprintf\()?("(?:[^"\\]|\\.)*")( \+)?|label := fmt\.Sprintf\(("[^"]*")`)
	for _, f := range []string{"health_ui.go", "security_ui.go"} {
		code, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range literal.FindAllStringSubmatch(string(code), -1) {
			s, err := strconv.Unquote(m[1] + m[3])
			if err != nil || s == "" || names[s] {
				continue
			}
			s = regexp.MustCompile(`%[a-z]`).ReplaceAllString(s, "7")
			if m[2] != "" {
				s += "x"
			}
			if !slices.ContainsFunc(known, func(re *regexp.Regexp) bool { return re.MatchString(s) }) {
				t.Errorf("%s: %q has no German text in en.json", f, s)
			}
		}
	}
}

// engineTexts returns what the app can translate from the engine, like Lang.cs.
func engineTexts(t *testing.T) []*regexp.Regexp {
	raw, err := os.ReadFile("../../desktop/ProxkubeDesktop/Assets/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var texts map[string]string
	if err := json.Unmarshal(raw, &texts); err != nil {
		t.Fatal(err)
	}
	hole := regexp.MustCompile(`\\\{\d+\\\}`) // {0} after QuoteMeta
	known := make([]*regexp.Regexp, 0, len(texts))
	for _, en := range texts {
		// a pattern needs enough text of its own
		if own := regexp.MustCompile(`\{\d+\}`).ReplaceAllString(en, ""); own != en && len(strings.TrimSpace(own)) < 8 {
			continue
		}
		known = append(known, regexp.MustCompile("^"+hole.ReplaceAllString(regexp.QuoteMeta(en), ".*?")+"$"))
	}
	return known
}
