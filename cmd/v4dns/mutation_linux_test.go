package main

import (
	"path/filepath"
	"testing"
)

func TestMutationLockExcludesAnotherOpenAndCanBeReused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v4dns.lock")
	first, err := lockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })

	second, err := lockFile(path)
	if err == nil {
		second.Close()
		t.Fatal("acquired a second lock before releasing the first")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err = lockFile(path)
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
}

func TestMutationCommandsRejectPositionalArguments(t *testing.T) {
	for _, command := range []string{"apply", "plan", "rollback"} {
		if err := run([]string{command, "unexpected"}); err == nil {
			t.Errorf("%s accepted a positional argument", command)
		}
	}
}
