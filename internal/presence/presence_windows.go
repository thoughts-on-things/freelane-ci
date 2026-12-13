package presence

import (
	"context"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	getSystemPowerStatus    = kernel32.NewProc("GetSystemPowerStatus")
	setThreadExecutionState = kernel32.NewProc("SetThreadExecutionState")
)

// Read reports the PC's power source. The agent runs as a service, apart
// from the signed-in session, so it can't tell idle time.
func Read(context.Context) State {
	var s State
	var power struct {
		ACLineStatus, BatteryFlag, BatteryLifePercent, SystemStatusFlag byte
		BatteryLifeTime, BatteryFullLifeTime                            uint32
	}
	if ok, _, _ := getSystemPowerStatus.Call(uintptr(unsafe.Pointer(&power))); ok != 0 {
		s.OnBattery = power.ACLineStatus == 0
	}
	return s
}

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

// KeepAwake stops sleep until release is called. The setting belongs to a
// thread, so one locked thread holds it.
func KeepAwake() (release func(), err error) {
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		// It returns the previous state, or 0 on failure, when sleeping
		// anyway is all that can happen.
		_, _, _ = setThreadExecutionState.Call(esContinuous | esSystemRequired)
		<-done
		_, _, _ = setThreadExecutionState.Call(esContinuous)
	}()
	return func() { close(done) }, nil
}
