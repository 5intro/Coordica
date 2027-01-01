//go:build !windows

package selfupdate

func writeReadinessAnnouncement(dir, name string, receipt childReceipt) error {
	return writeControl(dir, name, receipt)
}
