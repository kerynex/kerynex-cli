package net

import (
	"strconv"

	kxerr "github.com/kerynex/kerynex-proto/errors"
)

// Error code constants. Canonical definitions are in kerynex-proto/errors.
// These local constants exist for use in switch statements (Go requires
// constants, not struct field access). Values must match kerynex-proto/errors.
const (
	// Auth module (1000-1999).
	CodeInvalidToken       int32 = 1001
	CodeTokenExpired       int32 = 1002
	CodeRefreshInvalid     int32 = 1003
	CodeRefreshReused      int32 = 1004
	CodeDeviceLimitExceed  int32 = 1005
	CodeRefreshRateLimited int32 = 1006
	CodeInvalidFrame       int32 = 1007
	CodeConnectionReplaced int32 = 1008

	// Auth — verification codes (1100-1199).
	CodeVerifyCodeRateLimited    int32 = 1101
	CodeVerifyCodeDailyLimit     int32 = 1102
	CodeVerifyCodeSendFailed     int32 = 1103
	CodeVerifyTokenExpired       int32 = 1104
	CodeVerifyCodeInvalid        int32 = 1105
	CodeVerifyCodeTooManyAttempt int32 = 1106

	// Auth — password (1200-1299).
	CodeInvalidPassword  int32 = 1201
	CodeAccountLocked    int32 = 1202
	CodePasswordTooWeak  int32 = 1203
	CodeResetTokenInvald int32 = 1204
	CodePasswordNotSet   int32 = 1205
	CodeSamePassword     int32 = 1206
	CodePasswordAlrdySet int32 = 1207

	// User module (2000-2999).
	CodeUserNotFound       int32 = 2001
	CodeUsernameTaken      int32 = 2002
	CodeUsernameAlrdyChgd  int32 = 2003
	CodeInvalidUsernameF   int32 = 2004
	CodePhoneAlreadyBound  int32 = 2005
	CodeEmailAlreadyBound  int32 = 2006
	CodeNicknameTooLong    int32 = 2007
	CodeSignatureTooLong   int32 = 2008
	CodeDeviceNotFound     int32 = 2009
	CodeCannotRemoveCurDev int32 = 2010
	CodeUsernameReserved   int32 = 2011

	// Contact module (3000-3999).
	CodeAlreadyContacts     int32 = 3001
	CodeFriendRequestExists int32 = 3002
	CodeFriendReqNotFound   int32 = 3003
	CodeFriendReqHandled    int32 = 3004
	CodeCannotAddSelf       int32 = 3005
	CodeUserBlocked         int32 = 3006
	CodeNotContacts         int32 = 3007
	CodeAlreadyBlocked      int32 = 3008
	CodeNotBlocked          int32 = 3009
	CodeAgentPrivate        int32 = 3010
	CodeUseSendFriendReq    int32 = 3011
	CodeUseAddContact       int32 = 3012

	// Group module (4000-4999).
	CodeGroupNotFound      int32 = 4001
	CodeGroupDissolved     int32 = 4002
	CodeNotGroupMember     int32 = 4003
	CodeNotGroupOwner      int32 = 4004
	CodeAlreadyGroupMember int32 = 4005
	CodeGroupMemberLimit   int32 = 4006
	CodeGroupAgentLimit    int32 = 4007
	CodeCannotKickOwner    int32 = 4008
	CodeGroupNameInvalid   int32 = 4009
	CodeUserGroupLimit     int32 = 4010
	CodeInviteBlockedUser  int32 = 4011
	CodeOwnerCannotLeave   int32 = 4012
	CodeGroupTooFewMembers int32 = 4013

	// Conversation module (5000-5999).
	CodeConvNotFound  int32 = 5001
	CodeNotConvMember int32 = 5002
	CodeConvReadonly  int32 = 5003

	// Message module (6000-6999).
	CodeMsgNotFound        int32 = 6001
	CodeNotMsgSender       int32 = 6002
	CodeRecallTimeout      int32 = 6003
	CodeMsgAlreadyRecalled int32 = 6004
	CodeInvalidMsgType     int32 = 6005
	CodeMsgTooLong         int32 = 6006
	CodeSendBlocked        int32 = 6007
	CodeDuplicateMsg       int32 = 6008
	CodeStreamNotFound     int32 = 6009
	CodeStreamSeqInvalid   int32 = 6010
	CodeCardActionExpired  int32 = 6011
	CodeStreamAlreadyEnded int32 = 6012
	CodeMsgTypeMismatch    int32 = 6013
	CodeNotCardMsg         int32 = 6014

	// Agent module (7000-7999).
	CodeAgentNotFound         int32 = 7001
	CodeAgentDeleted          int32 = 7003
	CodeAgentUsernameTaken    int32 = 7004
	CodeNotAgentCreator       int32 = 7005
	CodeWebhookVerifyFailed   int32 = 7006
	CodeWebhookNotConfigured  int32 = 7007
	CodeIPNotAllowed          int32 = 7008
	CodeCommandsLimitExceeded int32 = 7009
	CodeAgentrootAlrdyExists  int32 = 7010
	CodeInvalidDeliveryConfig int32 = 7011
	CodeDeliveryModeMismatch  int32 = 7012

	// Media module (8000-8999).
	CodeFileTooLarge         int32 = 8001
	CodeUnsupportedFileType  int32 = 8002
	CodeUploadSessionExpired int32 = 8003
	CodeUploadSessionNotFnd  int32 = 8004
	CodeFileIncomplete       int32 = 8006
	CodeInvalidPurpose       int32 = 8007
	CodeFileNotFound         int32 = 8008

	// Push module (9000-9999).
	CodeInvalidPushToken    int32 = 9001
	CodeUnsupportedPushPlat int32 = 9002
	CodePushTokenNotFound   int32 = 9003
)

// RPCError represents a business error extracted from a connect.Error.
type RPCError struct {
	ErrorCode int32
	ErrorName string
	Metadata  map[string]string
}

func (e *RPCError) Error() string {
	if e.ErrorName != "" {
		return e.ErrorName
	}
	return "error_code=" + strconv.FormatInt(int64(e.ErrorCode), 10)
}

// RetryAfter returns the retry_after metadata value in seconds, or 0.
func (e *RPCError) RetryAfter() int64 {
	return metadataInt64(e.Metadata, "retry_after")
}

// AttemptsRemaining returns the attempts_remaining metadata value, or -1.
func (e *RPCError) AttemptsRemaining() int64 {
	v, ok := e.Metadata["attempts_remaining"]
	if !ok {
		return -1
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// ExtractErrorDetail extracts the first ErrorDetail from a connect.Error
// using kerynex-proto/errors.Parse. Returns nil if no ErrorDetail is found.
func ExtractErrorDetail(err error) *RPCError {
	detail := kxerr.Parse(err)
	if detail == nil {
		return nil
	}
	return &RPCError{
		ErrorCode: detail.Code,
		ErrorName: detail.Name,
		Metadata:  detail.Metadata,
	}
}

// ErrorCode extracts the business error code from an error, or 0.
func ErrorCode(err error) int32 {
	e := ExtractErrorDetail(err)
	if e == nil {
		return 0
	}
	return e.ErrorCode
}

// IsErrorCode checks whether the error carries the given business error code.
func IsErrorCode(err error, code int32) bool {
	return ErrorCode(err) == code
}

func metadataInt64(m map[string]string, key string) int64 {
	v, ok := m[key]
	if !ok {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}
