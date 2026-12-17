//go:build windows

package setup

import "golang.org/x/sys/windows"

// existingDrives lists drive letters that are actually present, using the
// logical-drive bitmask. Probing D:..Z: with GetDiskFreeSpaceEx one by one is
// what made the wizard hesitate before its window appeared: a disconnected
// network mapping or an empty card reader can block that call for seconds.
func existingDrives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var out []string
	for i := 0; i < 26; i++ {
		if mask&(1<<uint(i)) == 0 {
			continue
		}
		letter := string(rune('A' + i))
		out = append(out, letter+":")
	}
	return out
}

// freeBytes reports the free space on a drive root, e.g. "E:\\".
func freeBytes(root string) (uint64, bool) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return 0, false
	}
	var free, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &free, &total, &totalFree); err != nil {
		return 0, false
	}
	return free, true
}
