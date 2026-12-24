package cli

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func commandForExecution(path string, args []string) (*exec.Cmd, error) {
	resolved, err := exec.LookPath(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(resolved)) {
	case ".bat", ".cmd":
	default:
		return exec.Command(resolved, args...), nil
	}

	// cmd uses its own quoting rules instead of the Windows argv convention.
	// Quotes delimit each argument, but do not protect percent expansion.
	// Disable AutoRun and delayed expansion, and reject values that cannot
	// be forwarded safely through this quoted command line.
	quoted := make([]string, 0, len(args)+1)
	for i, value := range append([]string{resolved}, args...) {
		if strings.ContainsAny(value, "\"%\r\n\x00") {
			if i == 0 {
				return nil, fmt.Errorf("Windows batch file path contains an unsupported character")
			}
			return nil, fmt.Errorf("Windows batch argument %d contains an unsupported character", i)
		}
		quoted = append(quoted, `"`+value+`"`)
	}

	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, fmt.Errorf("find Windows command interpreter: %w", err)
	}
	cmd := exec.Command(filepath.Join(systemDir, "cmd.exe"))
	// /s removes the outer pair of quotes and leaves the quoted path and args.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `cmd.exe /d /e:on /v:off /s /c "` + strings.Join(quoted, " ") + `"`,
	}
	return cmd, nil
}
