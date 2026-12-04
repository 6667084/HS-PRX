package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

// maxSecretInputBytes bounds what is read from --*-stdin / --*-file so a wrong file or an
// endless pipe cannot exhaust memory.
const maxSecretInputBytes = 64 << 10

// stdinIsTerminal reports whether standard input is an interactive terminal. It is a variable
// so tests can simulate both interactive and piped invocations.
var stdinIsTerminal = func() bool {
	return isTerminalFD(os.Stdin.Fd())
}

// stdoutIsTerminal reports whether standard output is an interactive terminal (as opposed to
// journald, docker logs or a pipe). Secrets are only ever shown on a terminal.
var stdoutIsTerminal = func() bool {
	return isTerminalFD(os.Stdout.Fd())
}

// errSecretTooLong is returned when a line exceeds maxSecretInputBytes; it is never silently
// truncated into a shorter (and therefore different) secret.
var errSecretTooLong = fmt.Errorf("输入过长（单行最多 %d 字节）", maxSecretInputBytes)

// readLineCapped reads one line (without its terminator) and fails instead of truncating when
// the line is longer than limit bytes. It never consumes more than limit+1 bytes of a line, so
// an endless stream or a huge file cannot exhaust memory. io.EOF is returned only when nothing
// at all could be read.
func readLineCapped(r *bufio.Reader, limit int) (string, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		content := len(buf)
		if content > 0 && buf[content-1] == '\n' {
			content--
		}
		if content > limit {
			return "", errSecretTooLong
		}
		switch {
		case err == nil:
			return strings.TrimRight(string(buf), "\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(buf) > 0:
			return strings.TrimRight(string(buf), "\r\n"), nil
		default:
			return "", err
		}
	}
}

var (
	stdinSource *os.File
	stdinReader *bufio.Reader
)

// sharedStdin returns one buffered reader per stdin file so consecutive reads (for example a
// username prompt followed by a password line) never lose buffered input. The CLI is single
// threaded; the source check only matters for tests that swap os.Stdin.
func sharedStdin() *bufio.Reader {
	if stdinReader == nil || stdinSource != os.Stdin {
		stdinSource = os.Stdin
		stdinReader = bufio.NewReaderSize(os.Stdin, 4096)
	}
	return stdinReader
}

// readStdinLine reads a single line from standard input without its line terminator.
func readStdinLine() (string, error) {
	line, err := readLineCapped(sharedStdin(), maxSecretInputBytes)
	if errors.Is(err, io.EOF) {
		return "", errors.New("标准输入为空")
	}
	return line, err
}

// setTerminalEcho toggles echo of the terminal attached to stdin via stty(1), which exists on
// every supported macOS / Linux system. Failures are ignored: the worst case is that the typed
// secret is visible on screen, exactly as with a plain read.
func setTerminalEcho(on bool) error {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

// readHiddenLine prompts on stderr and reads one line from an interactive terminal with echo
// disabled. Echo is restored even if the user presses Ctrl-C. If echo cannot be disabled the
// prompt says so instead of pretending the input is hidden.
func readHiddenLine(prompt string) (string, error) {
	if err := setTerminalEcho(false); err != nil {
		fmt.Fprint(os.Stderr, prompt+"（注意：无法关闭回显，输入内容会显示在屏幕上）：")
		return readStdinLine()
	}
	fmt.Fprint(os.Stderr, prompt+"（输入内容不会显示）：")
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-sigCh:
			_ = setTerminalEcho(true)
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	line, err := readStdinLine()
	signal.Stop(sigCh)
	close(done)
	_ = setTerminalEcho(true)
	fmt.Fprintln(os.Stderr)
	return line, err
}

// promptLine prompts on stderr and reads one visible line from an interactive terminal.
func promptLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	return readStdinLine()
}

// resolveSecretFlag returns a secret supplied through exactly one of three channels:
//
//   - fromStdin: one line read from standard input (prompted without echo on a terminal),
//   - filePath:  the first line of a file (recommended for automation; keep it 0600),
//   - inline:    the legacy --pass style flag value, which stays visible in shell history
//     and in the process list of other local users.
//
// provided is false when none of them was used. The line terminator is stripped; other
// whitespace is preserved because it may be part of the secret.
func resolveSecretFlag(inline string, fromStdin bool, filePath string) (secret string, provided bool, err error) {
	filePath = strings.TrimSpace(filePath)
	sources := 0
	if inline != "" {
		sources++
	}
	if fromStdin {
		sources++
	}
	if filePath != "" {
		sources++
	}
	if sources == 0 {
		return "", false, nil
	}
	if sources > 1 {
		return "", false, errors.New("密码只能通过一种方式提供（命令行参数、--*-stdin 或 --*-file 三选一）")
	}
	switch {
	case inline != "":
		return inline, true, nil
	case fromStdin:
		var line string
		if stdinIsTerminal() {
			line, err = readHiddenLine("请输入密码")
		} else {
			line, err = readStdinLine()
		}
		if err != nil {
			return "", false, fmt.Errorf("从标准输入读取密码失败：%w", err)
		}
		if line == "" {
			return "", false, errors.New("从标准输入读取到的密码为空")
		}
		return line, true, nil
	default:
		f, err := os.Open(filePath)
		if err != nil {
			return "", false, fmt.Errorf("读取密码文件失败：%w", err)
		}
		defer f.Close()
		// Stop at the first newline: never wait for EOF (a FIFO may stay open) and never read
		// more than the first line of whatever the path points to.
		line, err := readLineCapped(bufio.NewReader(f), maxSecretInputBytes)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, fmt.Errorf("读取密码文件失败：%w", err)
		}
		if line == "" {
			return "", false, fmt.Errorf("密码文件 %s 的第一行为空", filePath)
		}
		return line, true, nil
	}
}
