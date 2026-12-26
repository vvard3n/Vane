package update

import (
	"strconv"
	"strings"
)

// relaunchArgs preserves launch flags (such as --config, --addr, --connect) while
// aligning the desktop tray startup mode with showWindow.
// When the original invocation is headless `web` mode, args are returned unchanged.
func relaunchArgs(origArgs []string, showWindow bool) []string {
	if len(origArgs) > 0 && origArgs[0] == "web" {
		out := make([]string, len(origArgs))
		copy(out, origArgs)
		return out
	}

	var out []string
	skipSub := true
	for _, a := range origArgs {
		if skipSub && a != "" && !strings.HasPrefix(a, "-") {
			skipSub = false
			if a == "tray" || a == "app" || a == "gui" {
				continue
			}
		} else if a != "" && !strings.HasPrefix(a, "-") {
			skipSub = false
		}
		if a == "-tray" || a == "--tray" ||
			strings.HasPrefix(a, "-tray=") || strings.HasPrefix(a, "--tray=") {
			continue
		}
		out = append(out, a)
	}
	if !showWindow {
		out = append([]string{"tray"}, out...)
	}
	return out
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func psSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func linuxRelaunchScript(pid int, exe string, args []string) string {
	var cmdParts []string
	cmdParts = append(cmdParts, shellQuote(exe))
	for _, a := range args {
		cmdParts = append(cmdParts, shellQuote(a))
	}
	return "pid=" + strconv.Itoa(pid) + "; i=0; " +
		"while [ $i -lt 150 ] && kill -0 $pid 2>/dev/null; do sleep 0.2; i=$((i+1)); done; " +
		"exec " + strings.Join(cmdParts, " ")
}

func windowsPowerShellRelaunchScript(pid int, exe string, args []string) string {
	var sb strings.Builder
	sb.WriteString("try { Wait-Process -Id ")
	sb.WriteString(strconv.Itoa(pid))
	sb.WriteString(" -Timeout 30 -ErrorAction SilentlyContinue } catch {}; ")
	sb.WriteString("Start-Process -FilePath ")
	sb.WriteString(psSingleQuote(exe))
	if len(args) > 0 {
		quoted := make([]string, len(args))
		for i, a := range args {
			quoted[i] = psSingleQuote(a)
		}
		sb.WriteString(" -ArgumentList ")
		sb.WriteString(strings.Join(quoted, ", "))
	}
	return sb.String()
}
