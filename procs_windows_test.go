// Copyright (c) 2025 Visvasity LLC

package runcmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// exeSuffix is the file name suffix of executables.
const exeSuffix = ".exe"

// testerPattern matches the command line of every runcmd-tester process.
const testerPattern = `\runcmd-tester`

// findProcesses returns the PIDs of this test run's processes whose command
// line contains pattern, like pgrep -f. Every tester binary lives under
// testDir, so its path in the command line limits the match to this run.
// Windows has no pgrep, so it queries Win32_Process through PowerShell,
// excluding the PowerShell process itself.
func findProcesses(t *testing.T, pattern string) ([]int, error) {
	quote := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	script := fmt.Sprintf(
		"Get-CimInstance Win32_Process | Where-Object { $_.ProcessId -ne $PID -and $_.CommandLine -and $_.CommandLine.Contains('%s') -and $_.CommandLine.Contains('%s') } | ForEach-Object { $_.ProcessId }",
		quote(testDir), quote(pattern))
	output, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		t.Error(err)
		return nil, err
	}
	fields := strings.Fields(string(output))
	if len(fields) == 0 {
		return nil, nil
	}
	pids := make([]int, len(fields))
	for i, field := range fields {
		pid, err := strconv.Atoi(field)
		if err != nil {
			return nil, err
		}
		pids[i] = pid
	}
	return pids, nil
}

// killProcesses forcibly terminates the given processes, like kill -9.
// Processes that have already exited are skipped: the PowerShell query in
// findProcesses is slow enough that some listed processes may be gone.
func killProcesses(t *testing.T, pids ...int) error {
	for _, pid := range pids {
		p, err := os.FindProcess(pid)
		if err != nil {
			continue // already exited
		}
		if err := p.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Error(err)
			return err
		}
	}
	return nil
}
