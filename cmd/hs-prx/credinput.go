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
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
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
		stdinReader = bufio.NewReaderSize(io.LimitReader(os.Stdin, maxSecretInputBytes), 4096)
	}
	return stdinReader
}

// readStdinLine reads a single line from standard input without its line terminator.
func readStdinLine() (string, error) {
	line, err := sharedStdin().ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		if errors.Is(err, io.EOF) {
			return "", errors.New("标准输入为空")
		}
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// setTerminalEcho toggles echo of the terminal attached to stdin via stty(1), which exists on
// every supported macOS / Linux system. Failures are ignored: the worst case is that the typed
// secret is visible on screen, exactly as with a plain read.
func setTerminalEcho(on bool) {
	arg := "-echo"
	if on {
		arg = "echo"
	}
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	_ = cmd.Run()
}

// readHiddenLine prompts on stderr and reads one line from an interactive terminal with echo
// disabled. Echo is restored even if the user presses Ctrl-C.
func readHiddenLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	setTerminalEcho(false)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-sigCh:
			setTerminalEcho(true)
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	line, err := readStdinLine()
	signal.Stop(sigCh)
	close(done)
	setTerminalEcho(true)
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
			line, err = readHiddenLine("请输入密码（输入内容不会显示）：")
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
		data, err := io.ReadAll(io.LimitReader(f, maxSecretInputBytes))
		if err != nil {
			return "", false, fmt.Errorf("读取密码文件失败：%w", err)
		}
		line := string(data)
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return "", false, fmt.Errorf("密码文件 %s 的第一行为空", filePath)
		}
		return line, true, nil
	}
}
