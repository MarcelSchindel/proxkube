package manifest

import (
	"bytes"
	"fmt"
	"reflect"
	"text/template"

	"github.com/MarcelSchindel/proxkube/internal/assets"
)

// Render loads a manifest template by name from the embedded filesystem and
// renders it using text/template with vars as the data context.
// vars must be a struct or nil (for static manifests without any template actions).
// Fields tagged with `manifest:"required"` must be non-empty.
func Render(name string, vars any) (string, error) {
	if err := validateRequired(vars); err != nil {
		return "", fmt.Errorf("manifest %s: %w", name, err)
	}
	data, err := assets.ManifestFS.ReadFile("manifests/" + name)
	if err != nil {
		return "", fmt.Errorf("manifest %s: %w", name, err)
	}
	tmpl, err := template.New(name).Parse(string(data))
	if err != nil {
		return "", fmt.Errorf("manifest %s: parse: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, vars); err != nil {
		return "", fmt.Errorf("manifest %s: render: %w", name, err)
	}
	return buf.String(), nil
}

// validateRequired reflects over a struct and returns an error if any field
// tagged `manifest:"required"` holds its zero value.
func validateRequired(vars any) error {
	if vars == nil {
		return nil
	}
	rv := reflect.ValueOf(vars)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil
	}
	rt := rv.Type()
	for i := range rt.NumField() {
		f := rt.Field(i)
		if f.Tag.Get("manifest") != "required" {
			continue
		}
		fv := rv.Field(i)
		var empty bool
		switch fv.Kind() {
		case reflect.String:
			empty = fv.String() == ""
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			empty = fv.Int() == 0
		}
		if empty {
			return fmt.Errorf("required field %s is empty", f.Name)
		}
	}
	return nil
}
