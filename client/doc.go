// Package client is a thin, typed Go client for the Trickle read-only HTTP API.
//
// The API contract lives in docs/openapi.yaml. The generated files in this
// package are produced from that document by the repo-local generator in
// scripts/openapigen:
//
//	make openapi-client   # regenerate types.gen.go and client.gen.go
//	make openapi-check    # verify the committed generated files are current
//
//go:generate sh -c "cd ../scripts/openapigen && go run . -spec ../../docs/openapi.yaml -out ../../client"
package client
