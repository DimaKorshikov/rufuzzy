//go:build !(js && wasm)

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "rufuzzy-wasm must be compiled with GOOS=js GOARCH=wasm (run `make build-wasm`)")
	os.Exit(2)
}
