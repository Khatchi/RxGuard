package api

import _ "embed"

// OpenAPISpec embeds the contract-first OpenAPI 3.1 specification for /openapi.yaml and /docs.
//
//go:embed openapi.yaml
var OpenAPISpec []byte
