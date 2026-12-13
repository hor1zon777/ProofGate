package platform

import (
	"golang.org/x/sys/windows"
	"time"
)

// os.Mkdir(0700) alone does not restrict inherited Windows permissions.
// Only apply this ACL to a new private directory created by this program.
func privateDirectory(dir string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

func diskFree(directory string) (uint64, error) {
	p, e := windows.UTF16PtrFromString(directory)
	if e != nil {
		return 0, e
	}
	var n uint64
	e = windows.GetDiskFreeSpaceEx(p, &n, nil, nil)
	return n, e
}
func processCPU() (time.Duration, error) {
	var created, done, kernel, user windows.Filetime
	e := windows.GetProcessTimes(windows.CurrentProcess(), &created, &done, &kernel, &user)
	ticks := func(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100, e
}
