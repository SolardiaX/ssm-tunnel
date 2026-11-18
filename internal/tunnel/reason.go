package tunnel

import (
	"errors"
	"strings"

	"github.com/aws/smithy-go"
)

// Reason 是会话结束的原因。必须是枚举而不是布尔：正常收尾就是主动杀进程（空闲断开），
// 不区分"我主动杀的"和"它自己死的"，所有终止都会显示成错误，真实故障被埋掉（4.5）。
type Reason int

const (
	ReasonNone Reason = iota
	ReasonIdle
	ReasonUserStop
	ReasonShutdown
	ReasonServerIdle
	ReasonCredentials
	ReasonTargetNotConnected
	ReasonThrottled
	ReasonAccessDenied
	ReasonPortInUse
	ReasonPluginDied
)

var reasonText = map[Reason]string{
	ReasonNone:               "",
	ReasonIdle:               "已空闲断开",
	ReasonUserStop:           "已断开",
	ReasonShutdown:           "已退出",
	ReasonServerIdle:         "服务端空闲超时，已断开（可以在账号的 Session Manager 首选项里调大服务端空闲超时）",
	ReasonCredentials:        "凭证过期或无效，请重新登录",
	ReasonTargetNotConnected: "实例的 SSM Agent 不在线；如果实例可能已被销毁重建，请刷新实例列表",
	ReasonThrottled:          "请求被限流",
	ReasonAccessDenied:       "无权连接这台实例",
	ReasonPortInUse:          "本地端口被占用",
	ReasonPluginDied:         "session-manager-plugin 异常退出",
}

func (r Reason) String() string { return reasonText[r] }

// IsError 判断这个结束原因是否算错误。只有算错误的才写入 lastError（4.5）。
func (r Reason) IsError() bool {
	switch r {
	case ReasonNone, ReasonIdle, ReasonUserStop, ReasonShutdown, ReasonServerIdle:
		return false
	}
	return true
}

// Classify 按 SDK 错误类型判断失败类别。分类之后才补救：尤其"凭证过期"必须是判定出来的，
// 不能当成所有失败的默认解释，否则网络抖动时用户会收到一堆假的"请重新登录"（4.5）。
func Classify(err error) Reason {
	if err == nil {
		return ReasonNone
	}
	var pe *PortInUseError
	if errors.As(err, &pe) {
		return ReasonPortInUse
	}
	var api smithy.APIError
	if errors.As(err, &api) {
		code := api.ErrorCode()
		switch {
		case code == "TargetNotConnected":
			return ReasonTargetNotConnected
		case code == "AccessDeniedException" || code == "AccessDenied":
			return ReasonAccessDenied
		case code == "ThrottlingException" || strings.Contains(api.ErrorMessage(), "Rate exceeded"):
			return ReasonThrottled
		case code == "ExpiredTokenException" || code == "UnrecognizedClientException" ||
			code == "InvalidClientTokenId" || code == "ExpiredToken":
			return ReasonCredentials
		}
	}
	return ReasonPluginDied
}

// classifyPluginOutput 按 plugin 的输出判断它为什么退出。
func classifyPluginOutput(tail []string) Reason {
	for _, l := range tail {
		if strings.Contains(l, "ExpiredToken") || strings.Contains(l, "UnrecognizedClient") {
			return ReasonCredentials
		}
		if strings.Contains(l, "TargetNotConnected") {
			return ReasonTargetNotConnected
		}
		if strings.Contains(l, "AccessDenied") {
			return ReasonAccessDenied
		}
	}
	return ReasonPluginDied
}
