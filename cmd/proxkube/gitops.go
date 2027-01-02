package main

// gitops.go – the state of the cluster in Git: shows, sets up and switches off,
// and looks after single add-ons. The rules are in internal/gitops.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	gitopspkg "github.com/MarcelSchindel/proxkube/internal/gitops"
)

const gitopsUsage = `usage: proxkube gitops status [--json]
  proxkube gitops plan [--with argocd|flux] [--json]   what "setup" would do, changes nothing
  proxkube gitops setup [--with argocd|flux]  writes the add-ons into Git and connects Argo CD or Flux
  proxkube gitops off                         disconnects it, all apps keep running
  proxkube gitops sync <addon> | --all        compare with Git now instead of within three minutes
  proxkube gitops follow <addon> on|off       follow Git by itself, or be compared only
  proxkube gitops auto <addon> on|off         off: changes in Git wait
  proxkube gitops history <addon> [--json]
  proxkube gitops rollback <addon> --id <rev> bring its files back to an earlier state
  proxkube gitops values <addon> [--file f] [--json]
  proxkube gitops values <addon> --file <f> --save - --sha <sha>   new content on stdin`

func buildGitopsDeps() gitopspkg.Deps {
	return gitopspkg.Deps{Installed: fetchAddonStatus, HelmRepos: helmRepoURLs, Exec: execInFirstPod, Ignore: ignoreInGit}
}

// gitopsContext limits a command, the longest wait in it is five minutes.
func gitopsContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Minute)
}

func runGitopsCLI(cfg runtimeConfig, _ string, args []string) error {
	ctx, cancel := gitopsContext()
	defer cancel()
	d := buildGitopsDeps()
	switch sub := detectGitopsSubcommand(args); sub {
	case "status", "":
		return gitopsStatus(ctx, cfg, hasFlag(args, "--json"))
	case "plan":
		return gitopsPlan(ctx, cfg, flagString(args, "--with"), hasFlag(args, "--json"))
	case "setup":
		return gitopspkg.Setup(ctx, cfg, d, flagString(args, "--with"))
	case "off":
		return gitopspkg.Off(ctx, cfg, d)
	case "sync", "follow", "auto", "history", "rollback", "values":
		return gitopsOne(ctx, cfg, sub, args)
	}
	return errors.New(gitopsUsage)
}

func gitopsOne(ctx context.Context, cfg runtimeConfig, sub string, args []string) error {
	d := buildGitopsDeps()
	rest := collectCommandArgs(args, "gitops")
	name := firstPositional(rest)
	if sub == "sync" && hasFlag(args, "--all") {
		name = ""
	} else if !addonNameValid(name) {
		return errors.New(gitopsUsage)
	}
	switch sub {
	case "sync":
		if err := gitopspkg.Look(ctx, cfg, d, name); err != nil {
			return err
		}
		fmt.Println("✓ it is compared now")
		return nil
	case "history":
		return gitopsHistory(ctx, cfg, name, hasFlag(args, "--json"))
	case "rollback":
		rev := flagString(args, "--id")
		if !isRev(rev) {
			return errors.New(gitopsUsage)
		}
		if err := gitopspkg.Back(ctx, cfg, d, name, rev); err != nil {
			return err
		}
		fmt.Printf("✓ %s has its earlier state in Git again, it is applied now\n", name)
		return nil
	case "values":
		return gitopsValues(ctx, cfg, name, args)
	}
	mode := ""
	if len(rest) > 2 {
		mode = rest[2]
	}
	if mode != "on" && mode != "off" {
		return errors.New(gitopsUsage)
	}
	return gitopsSwitch(ctx, cfg, sub, name, mode == "on")
}

func gitopsSwitch(ctx context.Context, cfg runtimeConfig, sub, name string, on bool) error {
	if sub == "follow" {
		if err := gitopspkg.Follow(ctx, cfg, buildGitopsDeps(), name, on); err != nil {
			return err
		}
		fmt.Println(map[bool]string{true: "✓ " + name + " follows Git", false: "✓ " + name + " is compared only"}[on])
		return nil
	}
	if err := gitopspkg.Pause(ctx, cfg, buildGitopsDeps(), name, !on); err != nil {
		return err
	}
	fmt.Println(map[bool]string{true: "✓ " + name + " follows Git again", false: "✓ " + name + " is paused, changes in Git wait"}[on])
	return nil
}

func isRev(s string) bool {
	return len(s) >= 7 && len(s) <= 64 && strings.Trim(s, "0123456789abcdef") == ""
}

func gitopsStatus(ctx context.Context, cfg runtimeConfig, asJSON bool) error {
	st, err := gitopspkg.GetStatus(ctx, cfg, buildGitopsDeps())
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(st)
	}
	if !st.On {
		fmt.Println("GitOps is off. What it would do: proxkube gitops plan")
		return nil
	}
	fmt.Println("GitOps with " + gitopsTool(st.Tool))
	for _, g := range []struct {
		group gitopspkg.Group
		title string
	}{{gitopspkg.Apps, "Follow Git"}, {gitopspkg.Base, "Are compared only"}} {
		fmt.Println(g.title)
		for _, a := range st.Apps {
			if a.Group != g.group {
				continue
			}
			paused := ""
			if a.Group == gitopspkg.Apps && !a.Auto {
				paused = "paused"
			}
			fmt.Printf("  %-18s %-10s %-12s %s\n", a.Addon, a.Sync, a.Health, paused)
			if a.Message != "" {
				fmt.Println("    " + a.Message)
			}
			if len(a.Differs) > 0 {
				fmt.Println("    differs: " + strings.Join(a.Differs, ", "))
			}
		}
	}
	printOutside(st.Outside)
	return nil
}

func gitopsTool(name string) string {
	if name == "flux" {
		return "Flux"
	}
	return "Argo CD"
}

func printOutside(list []gitopspkg.Item) {
	if len(list) == 0 {
		return
	}
	fmt.Println("Not in Git")
	for _, it := range list {
		fmt.Printf("  %-18s %s\n", it.Addon, it.Why)
	}
}

func gitopsPlan(ctx context.Context, cfg runtimeConfig, with string, asJSON bool) error {
	p, err := gitopspkg.Plan(ctx, cfg, buildGitopsDeps(), with)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(p)
	}
	var out []gitopspkg.Item
	for _, g := range []gitopspkg.Group{gitopspkg.Apps, gitopspkg.Base} {
		fmt.Println(map[gitopspkg.Group]string{gitopspkg.Apps: "Would follow Git", gitopspkg.Base: "Would be compared only"}[g])
		for _, it := range p.Items {
			if it.Group == g {
				fmt.Printf("  %-18s %d files\n", it.Addon, it.Changes)
			}
		}
	}
	for _, it := range p.Items {
		if it.Group == gitopspkg.Outside {
			out = append(out, it)
		}
	}
	printOutside(out)
	fmt.Println("Nothing was changed.")
	return nil
}

func gitopsHistory(ctx context.Context, cfg runtimeConfig, name string, asJSON bool) error {
	list, err := gitopspkg.History(ctx, cfg, buildGitopsDeps(), name)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(list)
	}
	for _, h := range list {
		fmt.Printf("%.10s  %s  %-16s %s\n", h.Rev, h.Time.Local().Format("2006-01-02 15:04"), h.Who, h.Message)
	}
	return nil
}

func gitopsValues(ctx context.Context, cfg runtimeConfig, name string, args []string) error {
	d, file := buildGitopsDeps(), flagString(args, "--file")
	if flagString(args, "--save") == "-" {
		sha := flagString(args, "--sha")
		if sha == "" || file == "" {
			return errors.New("--file and --sha are required: the second proves that nobody changed the file in the meantime")
		}
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(b)) == "" {
			return errors.New("the new content is empty – not saved")
		}
		if err := gitopspkg.Save(ctx, cfg, d, name, file, string(b), sha); err != nil {
			return err
		}
		fmt.Printf("✓ %s of %s saved in Git, it is applied now\n", file, name)
		return nil
	}
	content, sha, files, err := gitopspkg.File(ctx, cfg, d, name, file)
	if err != nil {
		return err
	}
	if file == "" && len(files) > 0 {
		file = files[0]
	}
	if hasFlag(args, "--json") {
		return printJSON(map[string]any{"addon": name, "file": file, "files": files, "content": content, "sha": sha})
	}
	fmt.Print(content)
	return nil
}

// inGit changes an add-on while GitOps waits, then the new state is in Git.
func inGit(cfg runtimeConfig, name string, do func(v gitopspkg.Values) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	return gitopspkg.Around(ctx, cfg, buildGitopsDeps(), name, do)
}

func outOfGit(cfg runtimeConfig, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return gitopspkg.Forget(ctx, cfg, buildGitopsDeps(), name)
}

// ignoreInGit are differences between Git and the cluster that are wanted.
func ignoreInGit(name string) []gitopspkg.Ignored {
	var out []gitopspkg.Ignored
	diff := func(group, kind, path string) {
		out = append(out, gitopspkg.Ignored{Group: group, Kind: kind, Path: path})
	}
	if slices.Contains(addonsWithData, name) {
		// the backup stops an app for a moment; GitOps would start it again and
		// the backup would fail
		diff("apps", "Deployment", "/spec/replicas")
		diff("apps", "StatefulSet", "/spec/replicas")
	}
	switch name {
	case "homepage": // proxkube keeps the tiles up to date
		diff("", "ConfigMap", "/data/services.yaml")
	case "harbor": // the chart makes new checksums every time
		diff("apps", "Deployment", "/spec/template/metadata/annotations")
	}
	return out
}
