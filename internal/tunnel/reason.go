package tunnel

import (
	"errors"
	"strings"

	"github.com/aws/smithy-go"

	"ssm-tunnel/internal/msg"
)

// Reason is why a session ended. It must be an enum, not a boolean: a normal shutdown means we kill
// the process ourselves (idle disconnect), and without telling "we killed it" apart from "it died"
// every termination would show up as an error, burying real failures (4.5).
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
	ReasonStartFailed // the stopped instance could not be started (4.5); set by the connect flow, never by Classify
)

var reasonCode = map[Reason]string{
	ReasonNone:               "",
	ReasonIdle:               "idle",
	ReasonUserStop:           "user_stop",
	ReasonShutdown:           "shutdown",
	ReasonServerIdle:         "server_idle",
	ReasonCredentials:        "credentials",
	ReasonTargetNotConnected: "target_not_connected",
	ReasonThrottled:          "throttled",
	ReasonAccessDenied:       "access_denied",
	ReasonPortInUse:          "port_in_use",
	ReasonPluginDied:         "plugin_died",
	ReasonStartFailed:        "start_failed",
}

// Code is the stable code sent to the UI (TunnelStatus.reason); "" for ReasonNone.
func (r Reason) Code() string { return reasonCode[r] }

// Msg is the message for this reason ("reason.<code>"); the zero message for ReasonNone.
func (r Reason) Msg() msg.M {
	if r == ReasonNone {
		return msg.M{}
	}
	return msg.New("reason." + r.Code())
}

// String is the English text of the reason.
func (r Reason) String() string { return r.Msg().String() }

// IsError reports whether this reason counts as an error. Only errors are written to lastError (4.5).
func (r Reason) IsError() bool {
	switch r {
	case ReasonNone, ReasonIdle, ReasonUserStop, ReasonShutdown, ReasonServerIdle:
		return false
	}
	return true
}

// Classify determines the failure category from the SDK error type. Classify first, then remedy:
// "credentials expired" in particular must be detected, not used as the default explanation for
// every failure, or a flaky network would flood the user with bogus "sign in again" prompts (4.5).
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
		case code == "AccessDeniedException" || code == "AccessDenied" || code == "UnauthorizedOperation": // EC2 says UnauthorizedOperation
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

// classifyPluginOutput determines why the plugin exited from its output.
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
