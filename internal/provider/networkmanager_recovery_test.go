package provider

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type nmRunnerFunc func(context.Context, ...string) (string, error)

func (f nmRunnerFunc) Run(ctx context.Context, args ...string) (string, error) {
	return f(ctx, args...)
}

func TestNetworkManagerCancelAfterProfileChange(t *testing.T) {
	for _, step := range []string{"modify", "reapply", "verify"} {
		t.Run(step, func(t *testing.T) {
			m, fake := newFakeNetworkManager(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			recoveryCalls := 0
			m.runner = nmRunnerFunc(func(cmdCtx context.Context, args ...string) (string, error) {
				if err := cmdCtx.Err(); err != nil {
					return "", err
				}
				if ctx.Err() != nil {
					deadline, ok := cmdCtx.Deadline()
					if !ok || time.Until(deadline) > 20*time.Second {
						t.Errorf("expected a bounded recovery context, got %v, %t", deadline, ok)
					}
					recoveryCalls++
				}
				out, err := fake.Run(cmdCtx, args...)
				if ctx.Err() == nil && len(args) > 1 && args[1] == step {
					cancel()
					return "", ctx.Err()
				}
				return out, err
			})
			if step == "verify" {
				m.verify = func(verifyCtx context.Context) error {
					cancel()
					return verifyCtx.Err()
				}
			}
			err := m.apply(ctx, "9a7f2c1e-1111-4222-8333-123456789abc", []string{"8.8.8.8"}, nil)
			if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "original DNS settings were restored") {
				t.Fatalf("expected canceled apply with successful recovery, got %v", err)
			}
			if fake.properties["ipv4.dns"] != "9.9.9.9" || recoveryCalls < 3 {
				t.Fatalf("prior DNS not restored, properties %v, recovery calls %d", fake.properties, recoveryCalls)
			}
			if _, err := os.Stat(m.statePath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("successful recovery should remove state, got %v", err)
			}
		})
	}
}

func TestNetworkManagerFailedRecoveryStillAllowsManualRollback(t *testing.T) {
	m, fake := newFakeNetworkManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failRecovery := true
	m.runner = nmRunnerFunc(func(cmdCtx context.Context, args ...string) (string, error) {
		if err := cmdCtx.Err(); err != nil {
			return "", err
		}
		if args[0] == "device" && args[1] == "reapply" && failRecovery {
			if ctx.Err() == nil {
				cancel()
				return "", ctx.Err()
			}
			return "", errors.New("recovery device reapply failed")
		}
		return fake.Run(cmdCtx, args...)
	})
	err := m.apply(ctx, "9a7f2c1e-1111-4222-8333-123456789abc", []string{"8.8.8.8"}, nil)
	if err == nil || !strings.Contains(err.Error(), "rollback state retained") {
		t.Fatalf("expected failed recovery with rollback state, got %v", err)
	}
	if fake.properties["ipv4.dns"] != "9.9.9.9" {
		t.Fatalf("prior DNS should be restored to the persistent profile: %v", fake.properties)
	}
	if _, err := os.Stat(m.statePath); err != nil {
		t.Fatalf("failed recovery did not retain state: %v", err)
	}
	failRecovery = false
	if err := m.rollback(context.Background()); err != nil {
		t.Fatalf("manual rollback retry failed: %v", err)
	}
	if _, err := os.Stat(m.statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("manual rollback should remove state, got %v", err)
	}
}
