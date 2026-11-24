package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestNoAPIInternalImports keeps the CLI able to leave the api module: it may
// depend on internal/cli only, never on the API side (dto, domain, service,
// config...). The HTTP contract reaches it through internal/cli/apiclient,
// generated from docs/openapi.json (make -C api gen-client).
func TestNoAPIInternalImports(t *testing.T) {
	const modulePath = "github.com/ostrakon-app/ostrakon/api"

	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}",
		modulePath+"/cmd/ostra", modulePath+"/internal/cli/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}

	for _, pkg := range strings.Fields(string(out)) {
		if !strings.HasPrefix(pkg, modulePath+"/") {
			continue
		}
		rel := strings.TrimPrefix(pkg, modulePath+"/")
		if rel == "cmd/ostra" || strings.HasPrefix(rel, "internal/cli/") {
			continue
		}
		t.Errorf("the ostra CLI imports %s: only internal/cli/... may be imported, regenerate the client instead of reaching into the API", rel)
	}
}
