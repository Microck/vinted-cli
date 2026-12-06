package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunRejectsArgumentsWithoutEchoingThem(t *testing.T) {
	for _, args := range [][]string{{"--exit-code", "SECRET"}, {"--SECRET"}} {
		var stdout, stderr bytes.Buffer
		code := run(args, strings.NewReader(""), &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || stderr.String() != "provide --exit-code and pipe captured stderr to stdin\n" {
			t.Fatalf("exit=%d stdout=%q stderr=%q", code, &stdout, &stderr)
		}
	}
}

func TestRunLimitsCapturedInput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"--exit-code", "7"}
	input := strings.Repeat("x", maxInput)
	if code := run(args, strings.NewReader(input), &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("at limit: exit=%d stderr=%q", code, &stderr)
	}
	stdout.Reset()
	if code := run(args, strings.NewReader(input+"x"), &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.String() != "diagnostic input exceeds 1 MiB\n" {
		t.Fatalf("above limit: exit=%d stdout=%q stderr=%q", code, &stdout, &stderr)
	}
}
