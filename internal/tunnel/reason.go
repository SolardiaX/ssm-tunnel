package tunnel

import (
	"errors"
	"strings"

	"github.com/aws/smithy-go"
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
)

var reasonText = map[Reason]string{
	ReasonNone:               "",
	ReasonIdle:               "disconnected after being idle",
	ReasonUserStop:           "disconnected",
	ReasonShutdown:           "exited",
	ReasonServerIdle:         "disconnected by the server-side idle timeout (you can raise it in the account's Session Manager preferences)",
	ReasonCredentials:        "credentials expired or invalid; please sign in again",
	ReasonTargetNotConnected: "the instance's SSM Agent is offline; if the instance may have been replaced, refresh the instance list",
	ReasonThrottled:          "request throttled",
	ReasonAccessDenied:       "not authorized to connect to this instance",
	ReasonPortInUse:          "local port is in use",
	ReasonPluginDied:         "session-manager-plugin exited unexpectedly",
}

func (r Reason) String() string { return reasonText[r] }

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
