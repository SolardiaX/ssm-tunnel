package plugin

import (
	"os"
	"strings"
	"testing"
)

// 随 app 打包的 plugin 版本必须是直接启动参数格式实测过的那个版本（4.5）。升级 plugin 时两处要一起改，
// 并重新验证参数格式。
func TestPinnedVersionMatchesTested(t *testing.T) {
	data, err := os.ReadFile("../../third_party/session-manager-plugin/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(data)); got != TestedVersion {
		t.Fatalf("third_party 锁定的是 %s，代码里实测过的是 %s", got, TestedVersion)
	}
}
