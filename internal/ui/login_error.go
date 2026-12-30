package ui

import (
	"fmt"

	"connectrpc.com/connect"
	tuinet "github.com/kerynex/kerynex-cli/internal/net"
)

func loginErrorText(err error) string {
	if d := tuinet.ExtractErrorDetail(err); d != nil {
		switch d.ErrorCode {
		case tuinet.CodeVerifyCodeRateLimited, tuinet.CodeAccountLocked:
			if wait := d.RetryAfter(); wait > 0 {
				return fmt.Sprintf("Too many attempts. Try again in %d seconds.", wait)
			}
			return "Too many attempts. Wait a minute before trying again."
		case tuinet.CodeVerifyCodeDailyLimit:
			return "Daily verification limit reached. Try again tomorrow."
		case tuinet.CodeVerifyCodeSendFailed:
			return "Could not send the code. Check your address and try again."
		case tuinet.CodeVerifyTokenExpired, tuinet.CodeVerifyCodeTooManyAttempt, tuinet.CodeResetTokenInvald:
			return "Verification expired. Press Esc to request a new code."
		case tuinet.CodeVerifyCodeInvalid:
			return "Incorrect verification code. Check the latest code and try again."
		case tuinet.CodePasswordNotSet, tuinet.CodeInvalidPassword:
			return "Sign-in failed. Check your password or press Esc to use a verification code."
		case tuinet.CodePasswordTooWeak:
			return "Use at least 8 characters with uppercase, lowercase and a digit."
		case tuinet.CodeSamePassword:
			return "Choose a different password."
		}
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return "Could not reach the server. Check your connection and try again."
	case connect.CodeResourceExhausted:
		return "Too many requests. Wait before trying again."
	default:
		return "Sign-in failed. Check your details and try again."
	}
}
