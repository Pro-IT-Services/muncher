package api

import (
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestSpecMatchesRoutes fails when a route is added without documenting it,
// or the document describes a route that does not exist.
func TestSpecMatchesRoutes(t *testing.T) {
	var spec struct {
		OpenAPI string                    `yaml:"openapi"`
		Paths   map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("openapi.yaml does not parse: %v", err)
	}
	if !strings.HasPrefix(spec.OpenAPI, "3.") {
		t.Fatalf("openapi version %q", spec.OpenAPI)
	}
	documented := map[string]bool{}
	for path, ops := range spec.Paths {
		for method := range ops {
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}

	implemented := map[string]bool{}
	for _, rt := range (&server{}).routes() {
		implemented[rt.method+" "+rt.path] = true
	}
	for _, rt := range setupRoutes(SetupDeps{}) {
		implemented[rt.method+" "+rt.path] = true
	}

	var missing, extra []string
	for k := range implemented {
		if !documented[k] {
			missing = append(missing, k)
		}
	}
	for k := range documented {
		if !implemented[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("routes not in openapi.yaml: %v", missing)
	}
	if len(extra) > 0 {
		t.Errorf("openapi.yaml documents routes that do not exist: %v", extra)
	}
}
