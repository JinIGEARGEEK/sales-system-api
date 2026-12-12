// Command rules-contract prints the rules contract (internal/rulescontract)
// as JSON. Regenerate the committed copy from the repo root with:
//
//	go run ./cmd/rules-contract > contracts/rules.json
package main

import (
	"fmt"
	"os"

	"github.com/igeargeek/sales-system-api/internal/rulescontract"
)

func main() {
	out, err := rulescontract.JSON()
	if err != nil {
		fmt.Fprintln(os.Stderr, "rules-contract:", err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintln(os.Stderr, "rules-contract:", err)
		os.Exit(1)
	}
}
