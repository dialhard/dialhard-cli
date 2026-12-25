//go:build darwin

package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func readSecretLine(r io.Reader, promptOut io.Writer, prompt string) (string, error) {
	if prompt != "" {
		fmt.Fprint(promptOut, prompt)
	}
	if f, ok := r.(*os.File); ok {
		if info, err := f.Stat(); err == nil && (info.Mode()&os.ModeCharDevice) != 0 {
			fd := f.Fd()
			var orig syscall.Termios
			if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, syscall.TIOCGETA, uintptr(unsafe.Pointer(&orig)), 0, 0, 0); errno == 0 {
				noEcho := orig
				noEcho.Lflag &^= syscall.ECHO
				_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, fd, syscall.TIOCSETA, uintptr(unsafe.Pointer(&noEcho)), 0, 0, 0)
				defer func() {
					_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, fd, syscall.TIOCSETA, uintptr(unsafe.Pointer(&orig)), 0, 0, 0)
					fmt.Fprintln(promptOut)
				}()
			}
		}
	}
	reader := bufio.NewReader(io.LimitReader(r, 8192))
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
