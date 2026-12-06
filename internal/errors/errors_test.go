package errors

import (
	"errors"
	"fmt"
	"testing"
)

func TestAppError_FormatAndUnwrap(t *testing.T) {
	cause := errors.New("connection refused")
	err := Wrap(CodeAvatarUnavailable, "cannot fetch avatar", cause)

	if got, want := err.Error(), "ERR_AVATAR_UNAVAILABLE: cannot fetch avatar: connection refused"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(err, cause) {
		t.Fatal("expected errors.Is to find the cause")
	}
	if got, want := New(CodeInvalidInput, "name is required").Error(), "ERR_INVALID_INPUT: name is required"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}

func TestExtractCode(t *testing.T) {
	wrapped := fmt.Errorf("render: %w", New(CodeEncodeFailed, "ffmpeg failed"))
	if got := ExtractCode(wrapped); got != CodeEncodeFailed {
		t.Fatalf("ExtractCode(wrapped) = %s, want %s", got, CodeEncodeFailed)
	}
	if got := ExtractCode(errors.New("plain")); got != CodeInvalidRequest {
		t.Fatalf("ExtractCode(plain) = %s, want %s", got, CodeInvalidRequest)
	}
}
