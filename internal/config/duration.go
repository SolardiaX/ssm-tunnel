package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// parseDuration 解析配置里的时长：Go 的 time.ParseDuration 格式，外加天数单位 d（如 30d），
// 以及裸数字 0。负数不允许。
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "0" {
		return 0, nil
	}
	var d time.Duration
	var err error
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int64
		n, err = strconv.ParseInt(days, 10, 64)
		if err == nil && n > int64(1<<63-1)/int64(24*time.Hour) {
			err = fmt.Errorf("超出范围")
		}
		d = time.Duration(n) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(s)
	}
	if err != nil {
		return 0, fmt.Errorf("不是合法的时长 %q（示例：30s、5m、2h、30d、0）", s)
	}
	if d < 0 {
		return 0, fmt.Errorf("时长不能为负数：%q", s)
	}
	return d, nil
}
