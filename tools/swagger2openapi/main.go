// Command swagger2openapi converts the swag output (OpenAPI 2.0 JSON) read from
// stdin into OpenAPI 3.0 JSON on stdout. The ostra client generator needs 3.x
// while swaggo v1 only emits 2.0 (docs/openapi.json stays the 2.0 source of truth).
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi2conv"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "swagger2openapi:", err)
		os.Exit(1)
	}
}

func run() error {
	var doc2 openapi2.T
	if err := json.NewDecoder(os.Stdin).Decode(&doc2); err != nil {
		return fmt.Errorf("decode swagger 2.0: %w", err)
	}
	doc3, err := openapi2conv.ToV3(&doc2)
	if err != nil {
		return fmt.Errorf("convert to openapi 3: %w", err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(doc3)
}
