// vinted-diagnostic classifies captured stderr without printing its contents.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Microck/vinted-cli/internal/diagnostic"
)

func main() {
	code := flag.Int("exit-code", -1, "exit code of the command being classified")
	flag.Parse()
	if *code < 0 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "provide --exit-code and pipe captured stderr to stdin")
		os.Exit(2)
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, (1<<20)+1))
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot read diagnostic input")
		os.Exit(1)
	}
	if len(b) > 1<<20 {
		fmt.Fprintln(os.Stderr, "diagnostic input exceeds 1 MiB")
		os.Exit(2)
	}
	if err := json.NewEncoder(os.Stdout).Encode(diagnostic.Classify(*code, string(b))); err != nil {
		fmt.Fprintln(os.Stderr, "cannot write diagnostic result")
		os.Exit(1)
	}
}
