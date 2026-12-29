package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// privateDir creates dir for the agent's settings, credential and VM disks,
// where only the service (SYSTEM) and administrators can read or change them:
// another user, or an unelevated program, could otherwise take the
// workstation's jobs or run code as the service.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	if err != nil {
		return fmt.Errorf("restricting %s to administrators: %w", dir, err)
	}
	return nil
}
