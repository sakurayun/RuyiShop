package service

import (
	"errors"
	"time"
)

var ErrWorkshopNotStarted = errors.New("尚未到兑换时间")

// 使用服务端时间判断，到达开始时刻即开放；提前提交属于正常业务限制，不计入失败次数。
func workshopStartError(start *time.Time, now time.Time) error {
	if start != nil && now.Before(*start) {
		return noCount(ErrWorkshopNotStarted)
	}
	return nil
}
