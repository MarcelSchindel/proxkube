package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	lc "github.com/MarcelSchindel/proxkube/internal/addon/lifecycle"
	"github.com/MarcelSchindel/proxkube/internal/addon/values"
)

// addonValuesReport is the output of `proxkube addon values <name> --json`.
type addonValuesReport struct {
	Addon         string `json:"addon"`
	Helm          bool   `json:"helm"`
	Release       string `json:"release,omitempty"`
	Namespace     string `json:"namespace,omitempty"`
	Chart         string `json:"chart,omitempty"`
	Generated     string `json:"generated"` // masked
	GeneratedErr  string `json:"generated_error,omitempty"`
	Override      string `json:"override"` // the user's own file, as written
	OverridePath  string `json:"override_path"`
	OverrideErr   string `json:"override_error,omitempty"`
	Deployed      string `json:"deployed"` // masked, `helm get values`
	DeployedErr   string `json:"deployed_error,omitempty"`
	OtherHelmArgs string `json:"other_helm_args,omitempty"`
}

// runAddonValues: addon values <name> [--json] | --save <file|-> | --reset
func runAddonValues(cfg runtimeConfig, args []string) error {
	rest := collectCommandArgs(args, "addon")
	if len(rest) < 2 || strings.HasPrefix(rest[1], "-") {
		return fmt.Errorf("usage: proxkube addon values <name> [--json] | --save <file|-> | --reset")
	}
	name := strings.TrimSpace(rest[1])
	if !addonNameValid(name) && name != "loki" {
		return fmt.Errorf("unknown addon '%s'", name)
	}

	if done, err := runAddonValuesWrite(name, rest[2:]); done || err != nil {
		return err
	}

	r := buildAddonValuesReport(cfg, name)
	if hasFlag(args, "--json") {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	printAddonValuesReport(r)
	return nil
}

// runAddonValuesWrite handles --save / --reset; done=false means "just show".
func runAddonValuesWrite(name string, flags []string) (done bool, err error) {
	for i, f := range flags {
		switch f {
		case "--reset":
			if err := values.SaveOverride(name, ""); err != nil {
				return true, err
			}
			fmt.Printf("Eigene Werte für %s entfernt.\n", name)
			return true, nil
		case "--save":
			if i+1 >= len(flags) {
				return true, fmt.Errorf("--save needs a file (or - for stdin)")
			}
			var b []byte
			if flags[i+1] == "-" {
				b, err = io.ReadAll(os.Stdin)
			} else {
				b, err = os.ReadFile(flags[i+1])
			}
			if err != nil {
				return true, err
			}
			if err := values.SaveOverride(name, string(b)); err != nil {
				return true, err
			}
			fmt.Printf("Eigene Werte für %s gespeichert: %s\n", name, values.OverridePath(name))
			return true, nil
		}
	}
	return false, nil
}

func buildAddonValuesReport(cfg runtimeConfig, name string) addonValuesReport {
	r := addonValuesReport{Addon: name, OverridePath: values.OverridePath(name)}
	if text, err := values.ReadOverride(name); err != nil {
		r.OverrideErr = err.Error()
	} else {
		r.Override = text
		if err := values.Validate(text); err != nil {
			r.OverrideErr = err.Error()
		}
	}

	release, ns, ok := addonHelmInfo(name)
	if name == "loki" {
		release, ns, ok = "loki", "monitoring", true
	}
	r.Helm = ok
	if !ok {
		return r
	}
	r.Release, r.Namespace, r.Chart = release, ns, chartRefForAddon(name)

	// The hooks print generated passwords ("save it …") to stdout – nothing to
	// install here, and the output must stay clean JSON.
	gen, genErr := withStdoutSilenced(func() (lc.Generated, error) { return lc.GeneratedValues(cfg, name) })
	if genErr != nil && gen.ValuesYAML == "" && gen.SetYAML == "" {
		r.GeneratedErr = genErr.Error()
	} else if m, err := gen.Combined(); err != nil {
		r.GeneratedErr = err.Error()
	} else if text, err := values.ToYAML(values.Mask(m)); err != nil {
		r.GeneratedErr = err.Error()
	} else {
		r.Generated = text
	}
	r.OtherHelmArgs = strings.Join(gen.OtherArgs, " ")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := runHelmCapture(ctx, []string{"get", "values", release, "-n", ns, "-o", "yaml"}, false)
	switch {
	case err != nil && strings.Contains(out, "not found"):
		r.DeployedErr = "nicht installiert"
	case err != nil:
		r.DeployedErr = strings.TrimSpace(out + " " + err.Error())
	default:
		r.Deployed = values.MaskYAML(strings.TrimPrefix(strings.TrimSpace(out), "USER-SUPPLIED VALUES:"))
		if strings.TrimSpace(r.Deployed) == "null" {
			r.Deployed = ""
		}
	}
	return r
}

func printAddonValuesReport(r addonValuesReport) {
	section := func(title, body, errText string) {
		fmt.Printf("── %s ──\n", title)
		switch {
		case errText != "":
			fmt.Printf("(%s)\n\n", errText)
		case strings.TrimSpace(body) == "":
			fmt.Print("(keine)\n\n")
		default:
			fmt.Println(strings.TrimRight(body, "\n"))
			fmt.Println()
		}
	}
	if !r.Helm {
		fmt.Printf("%s wird nicht per Helm installiert – es gibt keine Helm-Werte.\n", r.Addon)
		return
	}
	fmt.Printf("%s: Release %s in %s (%s)\n\n", r.Addon, r.Release, r.Namespace, r.Chart)
	section("Von proxkube erzeugt (Geheimnisse maskiert)", r.Generated, r.GeneratedErr)
	section("Eigene Werte – "+r.OverridePath, r.Override, r.OverrideErr)
	section("Im Cluster aktiv (helm get values, maskiert)", r.Deployed, r.DeployedErr)
}

// withStdoutSilenced runs fn with os.Stdout pointed at the null device.
func withStdoutSilenced[T any](fn func() (T, error)) (T, error) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return fn()
	}
	old := os.Stdout
	os.Stdout = null
	defer func() {
		os.Stdout = old
		null.Close()
	}()
	return fn()
}
