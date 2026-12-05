// Package memstat 进程内存诊断：Go 堆的使用情况 + 容器 cgroup 的内存构成（进程内存 anon / 文件缓存 file）。
//
// 背景：Zeabur 的内存曲线是容器 cgroup 的总量，其中既有进程真正占用的内存，也有内核为读写上传文件
// 做的页缓存（可回收）。只看总量分不清「内存泄漏」还是「缓存」，这里把两者都记下来：
// 每小时打一行日志，超管也可以在 GET /api/v1/admin/system/runtime 随时查看。
package memstat

import (
	"bufio"
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// DefaultSoftLimit 没有设置 GOMEMLIMIT 时给 Go 运行时的软内存上限：接近它时 GC 更积极，并把空闲内存还给系统。
// 软上限不会导致崩溃（超过只是更频繁地 GC）。
const DefaultSoftLimit = int64(2) << 30

// Snapshot 一次内存快照（字节）。
type Snapshot struct {
	HeapAlloc    uint64 `json:"heap_alloc"`    // 堆上存活对象
	HeapInuse    uint64 `json:"heap_inuse"`    // 正在使用的堆 span
	HeapIdle     uint64 `json:"heap_idle"`     // 空闲但还没还给系统的堆
	HeapReleased uint64 `json:"heap_released"` // 已还给系统的堆
	Sys          uint64 `json:"sys"`           // Go 运行时向系统要的总内存
	NumGC        uint32 `json:"num_gc"`
	Goroutines   int    `json:"goroutines"`
	SoftLimit    int64  `json:"soft_limit"`
	// 容器 cgroup（读不到时为 0）：Current 总量，Anon 进程内存，File 页缓存（可回收）。
	CgroupCurrent int64 `json:"cgroup_current"`
	CgroupAnon    int64 `json:"cgroup_anon"`
	CgroupFile    int64 `json:"cgroup_file"`
	OOMKills      int64 `json:"oom_kills"`
	UptimeSeconds int64 `json:"uptime_seconds"`
}

var started = time.Now()

// ApplySoftLimit 没有 GOMEMLIMIT 环境变量时设置 DefaultSoftLimit；返回生效的上限。
func ApplySoftLimit() int64 {
	if strings.TrimSpace(os.Getenv("GOMEMLIMIT")) == "" {
		debug.SetMemoryLimit(DefaultSoftLimit)
	}
	return debug.SetMemoryLimit(-1)
}

// Take 采集一次快照。
func Take() Snapshot {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	s := Snapshot{HeapAlloc: m.HeapAlloc, HeapInuse: m.HeapInuse, HeapIdle: m.HeapIdle, HeapReleased: m.HeapReleased,
		Sys: m.Sys, NumGC: m.NumGC, Goroutines: runtime.NumGoroutine(), SoftLimit: debug.SetMemoryLimit(-1),
		UptimeSeconds: int64(time.Since(started).Seconds())}
	s.CgroupCurrent = readInt("/sys/fs/cgroup/memory.current")
	stat := readKV("/sys/fs/cgroup/memory.stat")
	s.CgroupAnon, s.CgroupFile = stat["anon"], stat["file"]
	s.OOMKills = readKV("/sys/fs/cgroup/memory.events")["oom_kill"]
	return s
}

// FreeOSMemory 立即做一次 GC 并把空闲内存还给系统（超管诊断用），返回之后的快照。
func FreeOSMemory() Snapshot {
	debug.FreeOSMemory()
	return Take()
}

// MB 便于日志阅读。
func MB(b uint64) float64 { return float64(b) / (1 << 20) }

// StartLogger 每 interval 调用一次 log（启动后先记一次）。
func StartLogger(ctx context.Context, interval time.Duration, log func(Snapshot)) {
	go func() {
		log(Take())
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				log(Take())
			}
		}
	}()
}

func readInt(path string) int64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func readKV(path string) map[string]int64 {
	out := map[string]int64{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) == 2 {
			if n, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
				out[parts[0]] = n
			}
		}
	}
	return out
}
