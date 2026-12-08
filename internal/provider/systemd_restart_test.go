package provider

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestRestartResolvedRecoversOnlyFromStartLimit(t *testing.T) {
	restartErr := errors.New("initial restart failed")
	retryErr := errors.New("operation failed after initial restart")
	for _, tt := range []struct {
		name        string
		result      string
		failCommand string
		wantCalls   []string
		wantError   error
	}{
		{"normal", "", "", []string{"restart"}, nil},
		{"service failure", "exit-code", "initial", []string{"restart", "show"}, restartErr},
		{"start limit", "start-limit-hit\n", "initial", []string{"restart", "show", "reset-failed", "restart"}, nil},
		{"reset failure", "start-limit-hit", "reset-failed", []string{"restart", "show", "reset-failed"}, retryErr},
		{"retry failure", "start-limit-hit", "restart", []string{"restart", "show", "reset-failed", "restart"}, retryErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			err := restartResolvedWithSystemctl(context.Background(), func(_ context.Context, args ...string) (string, error) {
				command := args[0]
				calls = append(calls, command)
				if args[len(args)-1] != "systemd-resolved.service" {
					t.Fatalf("unexpected unit: %v", args)
				}
				if len(calls) == 1 && tt.failCommand != "" {
					return "", restartErr
				}
				if command == tt.failCommand {
					return "", retryErr
				}
				return tt.result, nil
			})
			if !errors.Is(err, tt.wantError) || !slices.Equal(calls, tt.wantCalls) {
				t.Fatalf("got %v with %v, want %v with %v", err, calls, tt.wantError, tt.wantCalls)
			}
		})
	}
}
