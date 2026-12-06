// Package errors defines structured error codes and the [AppError] type.
package errors

import (
	"errors"
	"fmt"
)

// Code identifies an error condition in JSON responses.
type Code string

const (
	CodeInvalidRequest    Code = "ERR_INVALID_REQUEST"
	CodeInvalidConfig     Code = "ERR_INVALID_CONFIG"
	CodeInvalidInput      Code = "ERR_INVALID_INPUT"
	CodeAvatarUnavailable Code = "ERR_AVATAR_UNAVAILABLE"
	CodeAvatarInvalid     Code = "ERR_AVATAR_INVALID"
	CodeFontsInvalid      Code = "ERR_FONTS_INVALID"
	CodePakInvalid        Code = "ERR_PAK_INVALID"
	CodeDependencyMissing Code = "ERR_DEPENDENCY_MISSING"
	CodeEncodeFailed      Code = "ERR_ENCODE_FAILED"
	CodeProcessTimeout    Code = "ERR_PROCESS_TIMEOUT"
	CodeOutputIO          Code = "ERR_OUTPUT_IO"
	CodeUnsupportedFormat Code = "ERR_UNSUPPORTED_FORMAT"
	CodeStoreIO           Code = "ERR_STORE_IO"
	CodeStoreIncompatible Code = "ERR_STORE_INCOMPATIBLE"
	CodeStoreLocked       Code = "ERR_STORE_LOCKED"
	CodeUnknownOp         Code = "ERR_UNKNOWN_OP"
	CodeShuttingDown      Code = "ERR_SHUTTING_DOWN"
	CodeQueueFull         Code = "ERR_QUEUE_FULL"
	CodeUpdateFailed      Code = "ERR_UPDATE_FAILED"
)

// AppError pairs a [Code] with a message and an optional underlying cause.
type AppError struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Cause   error  `json:"-"`
}

// Error formats e as "CODE: message" or "CODE: message: cause".
func (e *AppError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the underlying cause of e.
func (e *AppError) Unwrap() error {
	return e.Cause
}

// New returns an [AppError] with the given code and message.
func New(code Code, message string) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
	}
}

// Wrap returns an [AppError] wrapping cause with the given code and message.
func Wrap(code Code, message string, cause error) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Cause:   cause,
	}
}

// ExtractCode returns the [Code] from err if it wraps an [AppError], or [CodeInvalidRequest] otherwise.
func ExtractCode(err error) Code {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code
	}
	return CodeInvalidRequest
}
