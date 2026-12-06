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

const maxInput = 1 << 20

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("vinted-diagnostic", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	code := flags.Int("exit-code", -1, "exit code of the command being classified")
	err := flags.Parse(args)
	if err == flag.ErrHelp {
		fmt.Fprintln(stdout, "Usage: vinted-diagnostic --exit-code N < captured-stderr.txt")
		return 0
	}
	if err != nil || *code < 0 || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "provide --exit-code and pipe captured stderr to stdin")
		return 2
	}
	captured, err := io.ReadAll(io.LimitReader(stdin, maxInput+1))
	if err != nil {
		fmt.Fprintln(stderr, "cannot read diagnostic input")
		return 1
	}
	if len(captured) > maxInput {
		fmt.Fprintln(stderr, "diagnostic input exceeds 1 MiB")
		return 2
	}
	if err := json.NewEncoder(stdout).Encode(diagnostic.Classify(*code, string(captured))); err != nil {
		fmt.Fprintln(stderr, "cannot write diagnostic result")
		return 1
	}
	return 0
}
