//go:build windows

package selfupdate

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// swapBinary：Windows 上正在执行的 .exe 不能被删除/覆盖，但可以被 rename。
// 利用这点：先把 exePath -> exePath+".old"，再把 newBin 写到 exePath。
// 下次进程启动时 selfupdate.CleanupOldBinary() 会清掉 .old。
func swapBinary(exePath, newBin string) error {
	old := exePath + ".old"
	_ = os.Remove(old) // 旧的残留先清掉
	if err := os.Rename(exePath, old); err != nil {
		return fmt.Errorf("rename current to .old: %w", err)
	}
	if err := os.Rename(newBin, exePath); err != nil {
		// 失败时把 .old 还原回去
		_ = os.Rename(old, exePath)
		return fmt.Errorf("install new: %w", err)
	}
	return nil
}

// configureDetach：Windows 用 CREATE_NEW_PROCESS_GROUP + DETACHED_PROCESS，
// 让子进程脱离当前控制台 + 不继承父进程 fd。
func configureDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		// CREATE_NEW_PROCESS_GROUP = 0x00000200
		// DETACHED_PROCESS         = 0x00000008
		CreationFlags: 0x00000200 | 0x00000008,
	}
}
