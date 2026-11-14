// Copyright (c) 2025 Visvasity LLC

//go:build !windows

package runcmd

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// exeSuffix is the file name suffix of executables.
const exeSuffix = ""

// testerPattern matches the command line of every runcmd-tester process.
const testerPattern = "/runcmd-tester"

func findProcesses(t *testing.T, pattern string) ([]int, error) {
	output, err := exec.Command("pgrep", "-f", pattern).Output()
	if err != nil {
		if len(output) == 0 {
			return nil, nil
		}
		t.Error(err)
		return nil, err
	}
	fields := strings.Fields(string(output))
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

func killProcesses(t *testing.T, pids ...int) error {
	if len(pids) != 0 {
		cmd := exec.Command("kill", "-9")
		for _, pid := range pids {
			cmd.Args = append(cmd.Args, fmt.Sprintf("%d", pid))
		}
		if err := cmd.Run(); err != nil {
			t.Error(err)
			return err
		}
	}
	return nil
}
