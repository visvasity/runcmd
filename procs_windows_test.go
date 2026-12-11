// Copyright (c) 2025 Visvasity LLC

package runcmd

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// exeSuffix is the file name suffix of executables.
const exeSuffix = ".exe"

// testerPattern matches the command line of every runcmd-tester process.
const testerPattern = `\runcmd-tester`

// findProcesses returns the PIDs of this test run's processes whose command
// line contains pattern, like pgrep -f. Every tester binary lives under
// testDir, so its path in the command line limits the match to this run.
//
// Windows has no pgrep. Querying Win32_Process through WMI needs rights that an
// unprivileged user logged in over SSH lacks, so it lists the processes with a
// Toolhelp snapshot and reads their command lines with NtQueryInformationProcess,
// which works for the user's own processes.
func findProcesses(t *testing.T, pattern string) ([]int, error) {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Error(err)
		return nil, err
	}
	defer syscall.CloseHandle(snapshot)

	var pids []int
	var entry syscall.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = syscall.Process32First(snapshot, &entry); err == nil; err = syscall.Process32Next(snapshot, &entry) {
		cmdline, err := commandLine(entry.ProcessID)
		if err != nil {
			// Other users' processes and system processes cannot be opened, and
			// a process may exit after the snapshot; neither can be ours.
			if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) && !errors.Is(err, errorInvalidParameter) && !errors.Is(err, errProcessTerminating) {
				t.Logf("could not read the command line of process %d (skipped): %v", entry.ProcessID, err)
			}
			continue
		}
		if strings.Contains(cmdline, testDir) && strings.Contains(cmdline, pattern) {
			pids = append(pids, int(entry.ProcessID))
		}
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		t.Error(err)
		return nil, err
	}
	return pids, nil
}

// errProcessTerminating reports STATUS_PROCESS_IS_TERMINATING from
// NtQueryInformationProcess, for a process that has exited but is still held
// open by another process.
var errProcessTerminating = errors.New("process is terminating")

// errorInvalidParameter is ERROR_INVALID_PARAMETER, which OpenProcess returns
// for a process that has exited; the syscall package does not define it.
const errorInvalidParameter syscall.Errno = 87

var procNtQueryInformationProcess = syscall.NewLazyDLL("ntdll.dll").NewProc("NtQueryInformationProcess")

const (
	// processQueryLimitedInformation is the PROCESS_QUERY_LIMITED_INFORMATION
	// access right, which a user has on their own processes.
	processQueryLimitedInformation = 0x1000

	// processCommandLineInformation is the PROCESSINFOCLASS that returns a
	// process's command line as a UNICODE_STRING followed by its characters.
	processCommandLineInformation = 60
)

// commandLine returns the command line of the process with the given PID.
func commandLine(pid uint32) (string, error) {
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, pid)
	if err != nil {
		return "", err
	}
	defer syscall.CloseHandle(h)

	// The buffer is made of uint64s so that the UNICODE_STRING at its start is
	// aligned; NtQueryInformationProcess reports the size it needs when the
	// buffer is too small.
	buf := make([]uint64, 512)
	for {
		var needed uint32
		status, _, _ := procNtQueryInformationProcess.Call(uintptr(h), processCommandLineInformation,
			uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&needed)))
		if uint32(status) == 0 {
			break
		}
		switch uint32(status) {
		case 0xc000010a: // STATUS_PROCESS_IS_TERMINATING
			return "", errProcessTerminating
		case 0xc0000225: // STATUS_NOT_FOUND, for kernel processes like System
			return "", nil
		}
		if int(needed) > len(buf)*8 {
			buf = make([]uint64, (int(needed)+7)/8)
			continue
		}
		return "", fmt.Errorf("NtQueryInformationProcess for process %d failed with status %#x", pid, uint32(status))
	}
	us := (*struct {
		Length        uint16
		MaximumLength uint16
		Buffer        *uint16
	})(unsafe.Pointer(&buf[0]))
	if us.Buffer == nil {
		return "", nil
	}
	return syscall.UTF16ToString(unsafe.Slice(us.Buffer, us.Length/2)), nil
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
