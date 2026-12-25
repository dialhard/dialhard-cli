//go:build !darwin && !linux

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

func readSecretLine(r io.Reader, promptOut io.Writer, prompt string) (string, error) {
	if prompt != "" {
		fmt.Fprint(promptOut, prompt)
	}
	reader := bufio.NewReader(io.LimitReader(r, 8192))
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
