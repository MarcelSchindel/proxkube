package main

import (
	"encoding/json"
	"fmt"
)

// config_schema_cmd.go — `proxkube config-schema` prints configGroups as JSON
// so other front-ends (proxkube Desktop) can render the same config editor
// without duplicating the list of keys.

type schemaField struct {
	Key     string   `json:"key"`
	Type    string   `json:"type"`
	Label   string   `json:"label"`
	Desc    string   `json:"desc,omitempty"`
	Options []string `json:"options,omitempty"`
}

type schemaGroup struct {
	Title  string        `json:"title"`
	Fields []schemaField `json:"fields"`
}

func (t cfgFieldType) String() string {
	switch t {
	case cfgBool:
		return "bool"
	case cfgPassword:
		return "password"
	case cfgSelect:
		return "select"
	default:
		return "string"
	}
}

func configSchemaJSON() ([]byte, error) {
	groups := make([]schemaGroup, 0, len(configGroups))
	for _, g := range configGroups {
		sg := schemaGroup{Title: g.Title, Fields: make([]schemaField, 0, len(g.Fields))}
		for _, f := range g.Fields {
			sg.Fields = append(sg.Fields, schemaField{Key: f.Key, Type: f.Type.String(), Label: f.Label, Desc: f.Desc, Options: f.Options})
		}
		groups = append(groups, sg)
	}
	return json.MarshalIndent(map[string]any{"groups": groups}, "", "  ")
}

func runConfigSchema() error {
	out, err := configSchemaJSON()
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
