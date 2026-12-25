package cli

import (
	"regexp"
	"strings"
)

var (
	// Matches ANSI OSC sequences (\x1b] ... BEL or ST), CSI sequences (\x1b[ ... final byte),
	// and 2-byte ESC sequences.
	ansiOSCRe = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?`)
	ansiCSIRe = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	ansiEscRe = regexp.MustCompile(`\x1b[@-Z\\-_]`)
)

// sanitizeLine strips ANSI escape sequences and all C0/C1 control characters for single-line terminal display.
func sanitizeLine(s string) string {
	cleaned := stripANSISequences(s)
	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// sanitizeMultiline strips ANSI escape sequences and C0/C1 control characters while preserving \n and \t.
func sanitizeMultiline(s string) string {
	cleaned := stripANSISequences(s)
	var b strings.Builder
	b.Grow(len(cleaned))
	for _, r := range cleaned {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
		} else if r == '\r' {
			continue
		} else if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func stripANSISequences(s string) string {
	s = ansiOSCRe.ReplaceAllString(s, "")
	s = ansiCSIRe.ReplaceAllString(s, "")
	s = ansiEscRe.ReplaceAllString(s, "")
	return s
}
