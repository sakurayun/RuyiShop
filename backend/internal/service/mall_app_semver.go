package service

import (
	"strconv"
	"strings"
	"unicode"
)

// CompareSemver 比较两个版本。返回 -1/0/1。无法解析的版本视为 0.0.0。
func CompareSemver(a, b string) int {
	am, an, ap := parseSemver(a)
	bm, bn, bp := parseSemver(b)
	if am != bm {
		if am < bm {
			return -1
		}
		return 1
	}
	if an != bn {
		if an < bn {
			return -1
		}
		return 1
	}
	if ap != bp {
		if ap < bp {
			return -1
		}
		return 1
	}
	return 0
}

func parseSemver(raw string) (major, minor, patch int) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return 0, 0, 0
	}
	parts := strings.Split(s, ".")
	nums := [3]int{}
	for i := 0; i < 3 && i < len(parts); i++ {
		nums[i] = leadingInt(parts[i])
	}
	return nums[0], nums[1], nums[2]
}

func leadingInt(s string) int {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && unicode.IsDigit(rune(s[i])) {
		i++
	}
	if i == 0 {
		return 0
	}
	n, err := strconv.Atoi(s[:i])
	if err != nil {
		return 0
	}
	return n
}

func semverLooksValid(raw string) bool {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" {
		return false
	}
	major, _, _ := parseSemver(raw)
	return major > 0 || strings.HasPrefix(s, "0")
}
