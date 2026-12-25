package main

import (
	"encoding/json"
	"fmt"

	secretspkg "github.com/MarcelSchindel/proxkube/internal/observability/secrets"
)

// ── type aliases ──────────────────────────────────────────────────────────────

type secretsBuilt = secretspkg.Built

// ── shims ─────────────────────────────────────────────────────────────────────

func secretsDeps() secretspkg.Deps {
	return secretspkg.Deps{
		FetchAddonStatus: fetchAddonStatus,
		Apps:             appLogins,
	}
}

func buildSecrets(cfg runtimeConfig) (secretsBuilt, error) {
	return secretspkg.Build(cfg, secretsDeps())
}

func runSecrets(cfg runtimeConfig) error {
	return secretspkg.Run(cfg, secretsDeps())
}

type secretJSONRow struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Cmd   bool   `json:"cmd,omitempty"`
}

type secretJSONSection struct {
	Title string          `json:"title"`
	Rows  []secretJSONRow `json:"rows"`
	// only for apps that are no addons: what is needed to open them
	App     string `json:"app,omitempty"`
	Service string `json:"service,omitempty"`
	Port    int    `json:"port,omitempty"`
}

// runSecretsJSON prints all addon credentials in plaintext as JSON (for
// proxkube Desktop's "Zugänge" page). Nothing is written to disk or Vault.
func runSecretsJSON(cfg runtimeConfig) error {
	sections := secretspkg.BuildPlain(cfg, secretsDeps())
	out := make([]secretJSONSection, 0, len(sections))
	for _, s := range sections {
		js := secretJSONSection{Title: s.Title, Rows: []secretJSONRow{}}
		if s.App != nil {
			js.App, js.Service, js.Port = s.App.Name, s.App.Service, s.App.Port
		}
		for _, r := range s.Rows {
			if r.Key == "" && r.Value == "" {
				continue
			}
			js.Rows = append(js.Rows, secretJSONRow{Key: r.Key, Value: r.Value, Cmd: r.IsCmd})
		}
		out = append(out, js)
	}
	b, err := json.MarshalIndent(map[string]any{"sections": out}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func firstNonEmpty(values ...string) string {
	return secretspkg.FirstNonEmpty(values...)
}
