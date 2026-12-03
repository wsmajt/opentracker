package provider

import (
	"context"
	"errors"
	"testing"
)

func TestWithFailurePreservesMessageAndCause(t *testing.T) {
	err := WithFailure(FailureNetwork, context.Canceled)
	if err.Error() != context.Canceled.Error() || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected the cancellation error, got %v", err)
	}
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != FailureNetwork {
		t.Fatalf("expected a typed network failure, got %v", err)
	}
}
