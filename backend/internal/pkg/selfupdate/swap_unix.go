//go:build !windows

package selfupdate

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// swapBinary：Unix 上可以直接 rename 运行中的二进制（inode 不变）。
// 先把 exePath -> exePath+".bak"（留作人工 rollback 备份），
// 再把 newBin -> exePath。任何一步失败都尝试还原。
//
// 跨文件系统场景：newBin 通常落在 /tmp（tmpfs），而 exePath 可能在 /home、
// /opt 等独立挂载点上；os.Rename 跨设备会报 EXDEV("invalid cross-device link")。
// 这种情况下退回"先拷贝到目标目录、再同目录 rename"的两步法，保持最终替换的原子性。
func swapBinary(exePath, newBin string) error {
	if err := os.Chmod(newBin, 0o755); err != nil {
		return fmt.Errorf("chmod new bin: %w", err)
	}
	bak := exePath + ".bak"
	_ = os.Remove(bak)
	if err := os.Rename(exePath, bak); err != nil {
		return fmt.Errorf("backup current: %w", err)
	}
	if err := installNew(newBin, exePath); err != nil {
		// 还原备份，避免失联
		_ = os.Rename(bak, exePath)
		return fmt.Errorf("install new: %w", err)
	}
	return nil
}

// installNew 把 src 文件搬到 dst。优先 rename（同 FS 原子）；
// 跨 FS（EXDEV）时退回到「同目录拷贝 + 原子 rename」。
func installNew(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if !isCrossDevice(err) {
		return err
	}
	// 跨设备：拷到目标同目录的临时文件，再 rename。
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".pointshop-new-*")
	if err != nil {
		return fmt.Errorf("create temp in target dir: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	in, err := os.Open(src)
	if err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("open src: %w", err)
	}
	defer in.Close()

	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("copy to target fs: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("fsync new bin: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close new bin: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		cleanup()
		return fmt.Errorf("chmod staged: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		cleanup()
		return fmt.Errorf("rename staged into place: %w", err)
	}
	// 源文件已搬走，删掉 /tmp 上的原副本（失败也无所谓，下次 update 会覆盖）。
	_ = os.Remove(src)
	return nil
}

// isCrossDevice 识别 EXDEV：rename 跨文件系统时 syscall 层抛出。
func isCrossDevice(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.EXDEV
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		if errors.As(linkErr.Err, &errno) {
			return errno == syscall.EXDEV
		}
	}
	return false
}

// configureDetach：Unix 用 setsid 把子进程从父进程的进程组里摘出来。
func configureDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
}
